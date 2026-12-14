//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/protocol"
)

func TestExecStreamsWithoutStartingASession(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "rsand")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/rsand").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	run := func(args ...string) *exec.Cmd {
		return exec.Command(bin, append([]string{"--server", testhost.Host()}, args...)...)
	}
	const name = "exec-test"
	if out, err := run("create", "-d", "--name", name).CombinedOutput(); err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}
	t.Cleanup(func() { _, _ = run("kill", name).CombinedOutput() })

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	const arg = "spaces; 'quotes' $dollar\nnewline"
	cmd := exec.CommandContext(ctx, bin, "--server", testhost.Host(), "exec", name, "--", "sh", "-c", `
[ "$(id -u)" = 1000 ] && [ "$PWD" = /workspace ] && [ "$#" = 2 ] || exit 99
for fd in 0 1 2; do if [ -t "$fd" ]; then exit 98; fi; done
printf 'ready\000'; printf 'err\377' >&2
cat
printf '%s\000%s' "$1" "$2"
exit 42`, "sh", arg, "")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	// Both outputs must arrive while stdin is still open.
	for _, stream := range []struct {
		r    io.Reader
		want string
	}{{out, "ready\x00"}, {stderr, "err\xff"}} {
		got := make([]byte, len(stream.want))
		if _, err := io.ReadFull(stream.r, got); err != nil || string(got) != stream.want {
			t.Fatalf("stream before stdin EOF: got %q, %v; want %q", got, err, stream.want)
		}
	}
	payload := bytes.Repeat([]byte("\x00\x1d\xff\r\n"), 20000)
	sent := make(chan error, 1)
	go func() {
		_, err := in.Write(payload)
		sent <- errors.Join(err, in.Close())
	}()
	got, err := io.ReadAll(out)
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	if err != nil || !bytes.Equal(got, append(payload, arg+"\x00"...)) {
		t.Fatalf("stdout after stdin EOF: got %d bytes, %v; want payload and literal arguments", len(got), err)
	}
	if extra, err := io.ReadAll(stderr); err != nil || len(extra) > 0 {
		t.Fatalf("unexpected stderr: %q, %v", extra, err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("exec succeeded, want exit 42")
	} else if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != 42 {
		t.Fatalf("exec: %v, want exit 42", err)
	}

	// A command that doesn't read stdin must be able to finish even if its
	// caller never sends EOF.
	fast := exec.CommandContext(ctx, bin, "--server", testhost.Host(), "exec", name, "--", "true")
	if _, err := fast.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if out, err := fast.CombinedOutput(); err != nil || len(out) > 0 {
		t.Fatalf("exec true: %q, %v", out, err)
	}
	peer := testhost.As(testhost.Peer).Exec(ctx, protocol.ExecParams{Sandbox: name, Command: []string{"echo", "must-not-run"}})
	if out, err := peer.CombinedOutput(); err == nil || !strings.Contains(string(out), "belongs to another User") || strings.Contains(string(out), "must-not-run") {
		t.Fatalf("exec as another User: %q, %v", out, err)
	}
	if out, err := run("exec", "no-such-exec-sandbox", "--", "true").CombinedOutput(); err == nil || !strings.Contains(string(out), "no Sandbox named no-such-exec-sandbox") {
		t.Fatalf("exec missing Sandbox: %q, %v", out, err)
	}
	outList, err := run("list").Output()
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(outList)) {
		if columns := strings.Fields(line); len(columns) > 0 && columns[0] == name {
			if len(columns) != 4 {
				t.Fatalf("exec left a Session: %s", line)
			}
			return
		}
	}
	t.Fatalf("Sandbox missing from list:\n%s", outList)
}
