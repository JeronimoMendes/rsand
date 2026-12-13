// Package serverconfig loads the Docker reference Server's config file.
package serverconfig

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"

	"github.com/docker/go-units"
	"go.yaml.in/yaml/v3"

	"github.com/JeronimoMendes/rsand/internal/registrycache"
	"github.com/JeronimoMendes/rsand/protocol"
)

const DefaultPath = "/etc/rsand/server.yaml"

type Credentials struct {
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

type Config struct {
	Limits              protocol.Limits
	ExpiryNoticeOffsets [2]time.Duration
	// AllowedRegistries is nil when the file allows any registry.
	AllowedRegistries []string
	// RegistryCredentials are keyed by registry host, as in an image reference.
	RegistryCredentials map[string]Credentials
	RegistryMirror      string
}

type file struct {
	DefaultTTL          *string                `yaml:"default_ttl"`
	MaxTTL              *string                `yaml:"max_ttl"`
	ExpiryNoticeOffsets []time.Duration        `yaml:"expiry_notice_offsets"`
	MaxSandboxes        *int                   `yaml:"max_sandboxes"`
	CPU                 *int                   `yaml:"cpu"`
	Memory              *string                `yaml:"memory"`
	AllowedRegistries   []string               `yaml:"allowed_registries"`
	RegistryCredentials map[string]Credentials `yaml:"registry_credentials"`
	RegistryMirror      *string                `yaml:"registry_mirror"`
}

// Load reads path, filling in defaults for whatever it leaves out. A missing
// file means all defaults.
func Load(path string) (Config, error) {
	cfg := Config{
		Limits:         protocol.Limits{DefaultTTL: "8h", MaxTTL: "72h", CPU: 4, Memory: "8g"},
		RegistryMirror: registrycache.Mirror,
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return Config{}, err
	}
	var f file
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	if offsets := f.ExpiryNoticeOffsets; offsets != nil {
		if len(offsets) != 2 || offsets[0] <= offsets[1] || offsets[1] <= 0 {
			return Config{}, fmt.Errorf("%s: expiry_notice_offsets must be two positive durations in descending order", path)
		}
		cfg.ExpiryNoticeOffsets = [2]time.Duration(offsets)
	}
	set(&cfg.Limits.DefaultTTL, f.DefaultTTL)
	set(&cfg.Limits.MaxTTL, f.MaxTTL)
	set(&cfg.Limits.CPU, f.CPU)
	set(&cfg.Limits.Memory, f.Memory)
	cfg.Limits.MaxSandboxes = f.MaxSandboxes
	cfg.AllowedRegistries = f.AllowedRegistries
	cfg.RegistryCredentials = f.RegistryCredentials
	set(&cfg.RegistryMirror, f.RegistryMirror)
	if err := cfg.validate(); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

func set[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

func (c Config) validate() error {
	defaultTTL, err := time.ParseDuration(c.Limits.DefaultTTL)
	if err != nil || defaultTTL <= 0 {
		return fmt.Errorf("default_ttl %q is not a duration like 8h", c.Limits.DefaultTTL)
	}
	maxTTL, err := time.ParseDuration(c.Limits.MaxTTL)
	if err != nil || maxTTL < defaultTTL {
		return fmt.Errorf("max_ttl %q is not a duration of at least default_ttl", c.Limits.MaxTTL)
	}
	if c.Limits.CPU < 1 {
		return errors.New("cpu must be at least 1")
	}
	if m, err := units.RAMInBytes(c.Limits.Memory); err != nil || m <= 0 {
		return fmt.Errorf("memory %q is not a size like 8g", c.Limits.Memory)
	}
	if c.Limits.MaxSandboxes != nil && *c.Limits.MaxSandboxes < 0 {
		return errors.New("max_sandboxes can't be negative")
	}
	return nil
}
