//go:build integration

package integration_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/JeronimoMendes/rsand/internal/testhost"
)

func TestSessionsOutliveDetachAndTakeSeveralClients(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "rsand")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/rsand").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	project := func(extra string) string {
		dir := t.TempDir()
		yaml := "servers:\n  vm: { host: " + testhost.Host() + " }\ndefault: vm\n" + extra
		if err := os.WriteFile(filepath.Join(dir, "rsand.yaml"), []byte(yaml), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	customKey, defaultKey := project("detach_key: ctrl-g\n"), project("detach_key: ctrl-]\n")
	run := func(args ...string) (string, error) {
		cmd := exec.Command(bin, args...)
		cmd.Dir, cmd.Env = defaultKey, append(os.Environ(), "RSAND_SERVER=")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	listShows := func(want string) {
		t.Helper()
		var out string
		for range 50 {
			var err error
			if out, err = run("list"); err == nil && strings.Contains(out, want) {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatalf("list does not show %q:\n%s", want, out)
	}
	rsand := func(args ...string) string {
		t.Helper()
		out, err := run(args...)
		if err != nil {
			t.Fatalf("rsand %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return out
	}

	a := startTerminalWithTerm(t, customKey, bin, "made-up-term", "create", "--", "bash", "-c", "echo ready-first; exec bash")
	name := a.waitFor(`Created ([a-z]+-[a-z]+),`)[1]
	t.Cleanup(func() { _, _ = run("kill", name) })
	a.waitFor(`ready-first`)
	a.send("marker=$((6*7)); echo marker-$marker\r")
	a.waitFor(`marker-42`)

	b := startTerminal(t, defaultKey, bin, "attach", name)
	b.waitFor(`marker-42`)
	b.send("echo second-$((2*3))\r")
	b.waitFor(`second-6`)
	a.waitFor(`second-6`)
	listShows("bash (2 attached)")

	// Ctrl-] reaches the Session when the configured detach key is Ctrl-G.
	a.send("\x1dx\x15echo still-$((1+1))\r")
	a.waitFor(`still-2`)

	b.send("\x1d")
	b.waitExit()
	b.waitFor(`Detached\.`)
	listShows("bash (1 attached)")
	a.send("for i in {1..50}; do echo line-$i; done; echo after-$((5*5))\r")
	a.waitFor(`after-25`)

	history := rsand("attach", name, "--history")
	if !strings.Contains(history, "marker-42") || !strings.Contains(history, "after-25") {
		t.Fatalf("--history is missing the Session's scrollback:\n%s", history)
	}

	c := startTerminal(t, defaultKey, bin, "attach", name, "--", "bash", "-c", `printf '%s\n' "$1"; exec bash`, "bash", "ready-third;")
	if c.waitFor(`(?s)ready-third(;?).*?/workspace`)[1] != ";" {
		t.Fatal("the Session lost the literal trailing semicolon")
	}
	c.send("echo third-$((3*3))\r")
	c.waitFor(`third-9`)
	c.send("\x1d")
	c.waitExit()
	listShows("bash-2 (0 attached)")

	a.send("\x07")
	a.waitExit()
	a.waitFor(`Detached\.`)
	listShows("bash (0 attached)")

	d := startTerminalWithTerm(t, defaultKey, bin, "xterm-ghostty", "attach", name)
	d.waitFor(`Session \[1-2\]:`)
	d.send("1\r")
	d.waitFor(`after-25`)
	d.send("echo rejoined-$marker\r")
	d.waitFor(`rejoined-42`)
	d.send(`/opt/rsand/bin/tmux display-message -p 'client-term:#{client_termname}'` + "\r")
	if got := d.waitFor(`client-term:([a-z0-9-]+)`)[1]; got != "xterm-ghostty" {
		t.Fatalf("Ghostty client TERM = %q, want xterm-ghostty", got)
	}
	d.send("exit\r")
	d.waitExit()
}

type terminal struct {
	t    *testing.T
	ptmx *os.File
	done chan error

	mu    sync.Mutex
	out   bytes.Buffer
	ended bool
}

func startTerminal(t *testing.T, dir, bin string, args ...string) *terminal {
	t.Helper()
	return startTerminalWithTerm(t, dir, bin, "xterm-256color", args...)
}

func startTerminalWithTerm(t *testing.T, dir, bin, termName string, args ...string) *terminal {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "RSAND_SERVER=", "TERM="+termName)
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 40, Cols: 120})
	if err != nil {
		t.Fatal(err)
	}
	term := &terminal{t: t, ptmx: ptmx, done: make(chan error, 1)}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := ptmx.Read(buf)
			term.mu.Lock()
			term.out.Write(buf[:n])
			term.ended = err != nil
			term.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	go func() { term.done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = ptmx.Close()
	})
	return term
}

func (term *terminal) send(s string) {
	term.t.Helper()
	if _, err := term.ptmx.WriteString(s); err != nil {
		term.t.Fatal(err)
	}
}

func (term *terminal) waitFor(pattern string) []string {
	term.t.Helper()
	re := regexp.MustCompile(pattern)
	deadline := time.Now().Add(3 * time.Minute)
	for {
		term.mu.Lock()
		out, ended := term.out.String(), term.ended
		term.mu.Unlock()
		if m := re.FindStringSubmatch(out); m != nil {
			return m
		}
		if ended || time.Now().After(deadline) {
			term.t.Fatalf("no %q in the terminal:\n%s", pattern, out)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (term *terminal) waitExit() {
	term.t.Helper()
	select {
	case err := <-term.done:
		if err != nil {
			term.mu.Lock()
			defer term.mu.Unlock()
			term.t.Fatalf("exited with %v:\n%s", err, term.out.String())
		}
	case <-time.After(15 * time.Second):
		term.mu.Lock()
		defer term.mu.Unlock()
		term.t.Fatalf("still attached:\n%s", term.out.String())
	}
}
