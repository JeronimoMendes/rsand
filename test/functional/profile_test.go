package functional_test

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JeronimoMendes/rsand/internal/backend/docker"
	"github.com/JeronimoMendes/rsand/internal/cli"
	"github.com/JeronimoMendes/rsand/internal/daemon"
	"github.com/JeronimoMendes/rsand/protocol"
)

func TestProfilePushRejectsUnsafeOrIncompleteArchives(t *testing.T) {
	data := t.TempDir()
	backend, err := docker.New(docker.Config{DataDir: data, TmuxBinary: data})
	if err != nil {
		t.Fatal(err)
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(data, "profiles", me.Username)
	if err := os.Mkdir(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../missing-directory", filepath.Join(profile, "linked")); err != nil {
		t.Fatal(err)
	}
	connectBackend(t, daemon.Config{}, backend)
	for _, tc := range []struct {
		label  string
		header *tar.Header
	}{
		{"absolute", &tar.Header{Name: filepath.Join(data, "outside"), Typeflag: tar.TypeDir}},
		{"parent component", &tar.Header{Name: "nested/../outside", Typeflag: tar.TypeDir}},
		{"archive symlink", &tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "../missing-directory"}},
		{"existing symlink parent", &tar.Header{Name: "linked/file", Typeflag: tar.TypeReg}},
		{"existing symlink destination", &tar.Header{Name: "linked", Typeflag: tar.TypeReg}},
		{"incomplete", nil},
	} {
		t.Run(tc.label, func(t *testing.T) {
			var stream bytes.Buffer
			stream.WriteString("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"profile.push\"}\n")
			if tc.header != nil {
				w := tar.NewWriter(&stream)
				if err := w.WriteHeader(tc.header); err != nil {
					t.Fatal(err)
				}
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
			}
			conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: os.Getenv("RSAND_SOCKET"), Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			if _, err := stream.WriteTo(conn); err != nil {
				t.Fatal(err)
			}
			if err := conn.CloseWrite(); err != nil {
				t.Fatal(err)
			}
			var resp protocol.Response
			if err := json.NewDecoder(conn).Decode(&resp); err != nil {
				t.Fatal(err)
			}
			if resp.Error == nil || resp.Error.Code != protocol.CodeInvalidParams {
				t.Fatalf("expected archive refusal, got %+v (%v)", resp, resp.Error)
			}
		})
	}
}

func TestProfilePushRefusesCredentialsBeforeConnecting(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	t.Chdir(project)
	if err := os.Mkdir(filepath.Join(home, "skills"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "skills", "api-token.txt"), []byte("not a real credential"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ selected, refused string }{
		{".ssh/config", ".ssh/config"},
		{".aws/config", ".aws/config"},
		{".gnupg/pubring.kbx", ".gnupg/pubring.kbx"},
		{".netrc", ".netrc"},
		{".docker/config.json", ".docker/config.json"},
		{".config/gh/hosts.yml", ".config/gh/hosts.yml"},
		{"cloud-credentials.json", "cloud-credentials.json"},
		{"cert.PEM", "cert.PEM"},
		{".codex/auth.json", ".codex/auth.json"},
		{"local.key", "local.key"},
		{".env", ".env"},
		{"skills", "skills/api-token.txt"},
	} {
		t.Run(tc.selected, func(t *testing.T) {
			yaml := "profile:\n  push: [~/" + tc.selected + "]\n"
			if err := os.WriteFile("rsand.yaml", []byte(yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			code := cli.Rsand([]string{"--server", "unused", "profile", "push"}, &stdout, &stderr)
			if got := stderr.String(); code == 0 || !strings.Contains(got, tc.refused) || !strings.Contains(got, "looks like credentials") || !strings.Contains(got, "sign in inside a Sandbox") {
				t.Fatalf("exit %d, stderr: %s", code, got)
			}
		})
	}
}
