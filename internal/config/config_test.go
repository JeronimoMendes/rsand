package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/JeronimoMendes/rsand/internal/config"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestProjectConfigOverridesUserConfig(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	write(t, filepath.Join(home, ".config/rsand/rsand.yaml"), `
servers:
  myvps: { host: vps.example, ttl: 8h }
  lab: { host: lab }
default: myvps
template: base
detach_key: ctrl-a
profile:
  push: [~/.claude/skills]
`)
	write(t, filepath.Join(home, ".rsand.yaml"), `template: home-template`)
	write(t, filepath.Join(project, "rsand.yaml"), `
servers:
  myvps: { host: vps-proxy, ttl: 2h }
default: lab
template: backend-monorepo
`)

	cfg, err := config.Load(home, filepath.Join(project, "sub", "dir"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Template != "backend-monorepo" {
		t.Errorf("template = %q", cfg.Template)
	}
	if want := (config.Server{Host: "vps-proxy", TTL: 2 * time.Hour}); cfg.Servers["myvps"] != want {
		t.Errorf("myvps = %+v, want %+v", cfg.Servers["myvps"], want)
	}
	if cfg.Default != "lab" || cfg.Servers["lab"].Host != "lab" {
		t.Errorf("default = %q, servers = %+v", cfg.Default, cfg.Servers)
	}
	if want := filepath.Join(home, ".claude/skills"); len(cfg.Profile.Push) != 1 || cfg.Profile.Push[0] != want {
		t.Errorf("profile.push = %v, want [%s]", cfg.Profile.Push, want)
	}
	if i, _ := cfg.DetachKey.Find([]byte("ls\x01")); i != 2 {
		t.Errorf("ctrl-a found at %d, want 2", i)
	}
}

func TestProjectConfigRejectsSSHOptionAsHost(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	write(t, filepath.Join(project, "rsand.yaml"), "servers:\n  lab: {host: '-V'}\n")
	if _, err := config.Load(home, project); err == nil {
		t.Fatal("rsand.yaml accepted an SSH option as a host")
	}
}

func TestServerSelectionPrecedence(t *testing.T) {
	two := config.Config{Servers: map[string]config.Server{
		"a": {Host: "host-a", TTL: time.Hour},
		"b": {Host: "host-b"},
	}, Default: "b"}
	one := config.Config{Servers: map[string]config.Server{"only": {Host: "host-only"}}}

	tests := []struct {
		name, flag, env string
		cfg             config.Config
		want            config.Server
		wantErr         bool
	}{
		{name: "flag names an alias", flag: "a", env: "b", cfg: two, want: config.Server{Host: "host-a", TTL: time.Hour}},
		{name: "flag is a bare ssh alias with no config", flag: "myvps", want: config.Server{Host: "myvps"}},
		{name: "env beats default", env: "a", cfg: two, want: config.Server{Host: "host-a", TTL: time.Hour}},
		{name: "default", cfg: two, want: config.Server{Host: "host-b"}},
		{name: "only configured server", cfg: one, want: config.Server{Host: "host-only"}},
		{name: "ambiguous", cfg: config.Config{Servers: two.Servers}, wantErr: true},
		{name: "nothing", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("RSAND_SERVER", tt.env)
			got, err := tt.cfg.Server(tt.flag)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("Server(%q) = %+v, %v; want %+v, err %v", tt.flag, got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestDefaultDetachKeyIsCtrlRightBracket(t *testing.T) {
	cfg, err := config.Load(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{"abc\x1d", "abc\x1b[93;5u"} {
		if i, _ := cfg.DetachKey.Find([]byte(in)); i != 3 {
			t.Errorf("Find(%q) = %d, want 3", in, i)
		}
	}
	if i, _ := cfg.DetachKey.Find([]byte("\x01")); i != -1 {
		t.Errorf("ctrl-a matched the default detach key")
	}
}
