// Package config loads the client's optional rsand.yaml files.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

const fileName = "rsand.yaml"

type Server struct {
	Host string        // an ~/.ssh/config alias or hostname
	TTL  time.Duration // requested Sandbox TTL; zero leaves it to the Server
}

type Config struct {
	Servers   map[string]Server
	Default   string
	Template  string
	DetachKey DetachKey
	Profile   Profile
}

type Profile struct {
	Push []string
}

type file struct {
	Servers map[string]struct {
		Host string `yaml:"host"`
		TTL  string `yaml:"ttl"`
	} `yaml:"servers"`
	Default   *string `yaml:"default"`
	Template  *string `yaml:"template"`
	DetachKey *string `yaml:"detach_key"`
	Profile   struct {
		Push []string `yaml:"push"`
	} `yaml:"profile"`
}

// Load merges ~/.config/rsand/rsand.yaml, ~/.rsand.yaml and the nearest
// rsand.yaml at or above dir (stopping below home), later files winning.
func Load(home, dir string) (Config, error) {
	cfg := Config{Servers: map[string]Server{}, DetachKey: defaultDetachKey}
	paths := []string{filepath.Join(home, ".config", "rsand", fileName), filepath.Join(home, ".rsand.yaml")}
	if p := findProjectFile(home, dir); p != "" {
		paths = append(paths, p)
	}
	for _, p := range paths {
		if err := cfg.merge(home, p); err != nil {
			return Config{}, fmt.Errorf("%s: %w", p, err)
		}
	}
	return cfg, nil
}

func findProjectFile(home, dir string) string {
	for d := filepath.Clean(dir); d != filepath.Clean(home); {
		p := filepath.Join(d, fileName)
		if _, err := os.Stat(p); err == nil {
			return p
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
	return ""
}

func (c *Config) merge(home, path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var f file
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	for alias, s := range f.Servers {
		srv := Server{Host: s.Host}
		if srv.Host == "" {
			srv.Host = alias
		}
		if err := validateHost(srv.Host); err != nil {
			return fmt.Errorf("servers.%s.host: %w", alias, err)
		}
		if s.TTL != "" {
			if srv.TTL, err = time.ParseDuration(s.TTL); err != nil {
				return fmt.Errorf("servers.%s.ttl: %w", alias, err)
			}
		}
		c.Servers[alias] = srv
	}
	if f.Default != nil {
		c.Default = *f.Default
	}
	if f.Template != nil {
		c.Template = *f.Template
	}
	if f.DetachKey != nil {
		if c.DetachKey, err = ParseDetachKey(*f.DetachKey); err != nil {
			return err
		}
	}
	if f.Profile.Push != nil {
		c.Profile.Push = nil
		for _, p := range f.Profile.Push {
			if rest, ok := strings.CutPrefix(p, "~/"); ok {
				p = filepath.Join(home, rest)
			}
			c.Profile.Push = append(c.Profile.Push, p)
		}
	}
	return nil
}

// Server picks the Server from --server, then RSAND_SERVER, then default:,
// then the only configured server. A name that isn't a configured alias is
// used as the ssh host itself.
func (c Config) Server(flag string) (Server, error) {
	name := flag
	if name == "" {
		name = os.Getenv("RSAND_SERVER")
	}
	if name == "" {
		name = c.Default
	}
	if name == "" && len(c.Servers) == 1 {
		for alias := range c.Servers {
			name = alias
		}
	}
	if name == "" {
		if len(c.Servers) > 1 {
			aliases := slices.Sorted(maps.Keys(c.Servers))
			return Server{}, fmt.Errorf("several Servers configured (%s): pass --server or set default in rsand.yaml", strings.Join(aliases, ", "))
		}
		return Server{}, errors.New("no Server given: pass --server <ssh-alias>")
	}
	s, ok := c.Servers[name]
	if !ok {
		s = Server{Host: name}
	}
	if err := validateHost(s.Host); err != nil {
		return Server{}, err
	}
	return s, nil
}

func validateHost(host string) error {
	if strings.HasPrefix(host, "-") {
		return errors.New("an SSH host cannot start with a dash")
	}
	return nil
}
