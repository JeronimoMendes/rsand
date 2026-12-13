package serverconfig_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/JeronimoMendes/rsand/internal/serverconfig"
)

func TestRegistryMirrorConfig(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want *string
	}{
		{name: "Host cache by default"},
		{name: "disabled", yaml: "registry_mirror: \"\"\n", want: new(string)},
		{name: "external", yaml: "registry_mirror: https://mirror.example.com\n", want: new("https://mirror.example.com")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "server.yaml")
			if err := os.WriteFile(path, []byte(tt.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := serverconfig.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if (cfg.RegistryMirror == nil) != (tt.want == nil) {
				t.Fatalf("RegistryMirror = %v, want %v", cfg.RegistryMirror, tt.want)
			}
			if cfg.RegistryMirror != nil && *cfg.RegistryMirror != *tt.want {
				t.Fatalf("RegistryMirror = %q, want %q", *cfg.RegistryMirror, *tt.want)
			}
		})
	}
}
