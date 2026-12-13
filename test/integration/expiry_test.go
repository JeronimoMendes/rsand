//go:build integration

package integration_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

func TestAttachedClientsSeeBothExpiryNotices(t *testing.T) {
	serverConfig(t, "expiry_notice_offsets: [8s, 3s]")
	dir := t.TempDir()
	bin := filepath.Join(dir, "rsand")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/rsand").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	ctx := t.Context()
	c := connectSSH(t)
	s, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exec.Command(bin, "kill", s.Name, "--server", testhost.Host()).Run() })

	a := startTerminal(t, dir, bin, "--server", testhost.Host(), "attach", s.Name, "--", "sh", "-c", "echo notice-test-ready; exec sleep 60")
	a.waitFor(`notice-test-ready`)
	b := startTerminal(t, dir, bin, "--server", testhost.Host(), "attach", s.Name)
	b.waitFor(`notice-test-ready`)
	if _, err := c.ExtendSandbox(ctx, protocol.SandboxExtendParams{Name: s.Name, TTL: "14s"}); err != nil {
		t.Fatal(err)
	}
	for _, term := range []*terminal{a, b} {
		term.waitFor(`Sandbox expires in 8s`)
		term.waitFor(`Sandbox expires in 3s`)
	}
}

func TestExpiryWithNoClientAndAcrossDaemonRestarts(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "rsand")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/rsand").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	project := t.TempDir()
	yaml := "servers:\n  rsand-test-vm: { host: " + testhost.Host() + ", ttl: 20s }\ndefault: rsand-test-vm\n"
	if err := os.WriteFile(filepath.Join(project, "rsand.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	rsand := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir = dir
		server := testhost.Host()
		if dir == project {
			server = ""
		}
		cmd.Env = append(os.Environ(), "RSAND_SERVER="+server)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("rsand %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	elsewhere := t.TempDir()
	create := func(dir string, args ...string) (string, string) {
		t.Helper()
		out := rsand(dir, append([]string{"create", "--detach"}, args...)...)
		m := regexp.MustCompile(`Created ([a-z]+-[a-z]+),`).FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("create printed no Sandbox name:\n%s", out)
		}
		t.Cleanup(func() { _ = exec.Command(bin, "kill", m[1], "--server", testhost.Host()).Run() })
		return m[1], out
	}
	list := func() map[string]protocol.Sandbox {
		c, err := client.Connect(t.Context(), transport.SSH(testhost.Host()))
		if err != nil {
			return nil
		}
		defer func() { _ = c.Close() }()
		sandboxes, err := c.ListSandboxes(t.Context())
		if err != nil {
			return nil
		}
		m := map[string]protocol.Sandbox{}
		for _, s := range sandboxes {
			m[s.Name] = s
		}
		return m
	}
	waitFor := func(what string, timeout time.Duration, cond func(map[string]protocol.Sandbox) bool) map[string]protocol.Sandbox {
		t.Helper()
		for deadline := time.Now().Add(timeout); ; time.Sleep(time.Second) {
			if s := list(); s != nil && cond(s) {
				return s
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s; list = %+v", what, list())
			}
		}
	}
	dataLeft := func(name string) string {
		return testhost.Run(t, "sudo", "find", "/var/lib/rsand/sandboxes", "-mindepth", "1", "-maxdepth", "1", "-name", name)
	}

	destroyed := func(name string) func(map[string]protocol.Sandbox) bool {
		return func(s map[string]protocol.Sandbox) bool {
			_, exists := s[name]
			return !exists && sandboxNetworkID(t, name) == "" && dataLeft(name) == ""
		}
	}

	long, out := create(elsewhere, "--ttl", "100h")
	network := attachedSandboxNetworkID(t, long)
	if !strings.Contains(out, "TTL clamped to 72h") {
		t.Fatalf("create --ttl 100h did not report the clamp:\n%s", out)
	}
	if out := rsand(elsewhere, "extend", long, "--ttl", "2h"); strings.Contains(out, "clamped") || !strings.Contains(out, "expires in 2h") {
		t.Fatalf("extend --ttl 2h printed:\n%s", out)
	}
	mid, _ := create(elsewhere, "--ttl", "150s")
	short, _ := create(project)
	shortExpiry := list()[short].ExpiresAt
	if ttl := time.Until(shortExpiry); ttl > 20*time.Second {
		t.Fatalf("%s expires in %s, want the 20s TTL from rsand.yaml", short, ttl)
	}

	t.Cleanup(func() { _ = exec.Command("ssh", testhost.Host(), "sudo systemctl start rsand-serverd").Run() })
	testhost.Run(t, "sudo", "systemctl", "stop", "rsand-serverd")
	shortID := strings.TrimSpace(testhost.Run(t, "docker", "inspect", "--format", "{{.Id}}", sandboxResource(short)))
	testhost.Run(t, "docker", "stop", sandboxResource(long), sandboxResource(short))
	time.Sleep(time.Until(shortExpiry.Add(2 * time.Second)))
	since := strings.TrimSpace(testhost.Run(t, "date", "+%s.%N"))
	testhost.Run(t, "sudo", "systemctl", "start", "rsand-serverd")

	s := waitFor(short+" destroyed on start with its network and data removed", time.Minute, destroyed(short))
	until := strings.TrimSpace(testhost.Run(t, "date", "+%s.%N"))
	if got := testhost.Run(t, "docker", "events", "--since", since, "--until", until, "--filter", "container="+shortID, "--filter", "event=start"); got != "" {
		t.Fatalf("expired Sandbox was started before being destroyed:\n%s", got)
	}
	if _, ok := s[mid]; !ok {
		t.Fatalf("%s, not yet expired, is gone after the restart", mid)
	}
	s = waitFor(long+" started again", 2*time.Minute, func(s map[string]protocol.Sandbox) bool { return s[long].Status == protocol.StatusRunning })
	if ttl := time.Until(s[long].ExpiresAt); ttl > 2*time.Hour || ttl < 110*time.Minute {
		t.Fatalf("%s expires in %s after the restart, want the extended 2h", long, ttl)
	}
	testhost.Run(t, "docker", "exec", "-u", "rsand", sandboxResource(long), "docker", "info")
	if got := attachedSandboxNetworkID(t, long); got != network {
		t.Fatalf("%s is on network %s after Restart, want %s", long, got, network)
	}

	waitFor(mid+" destroyed by its rescheduled timer with its network and data removed", 3*time.Minute, destroyed(mid))

	if out := rsand(elsewhere, "extend", long, "--ttl", "100h"); !strings.Contains(out, "TTL clamped to 72h") {
		t.Fatalf("extend --ttl 100h did not report the clamp:\n%s", out)
	}
}
