package client

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/JeronimoMendes/rsand/protocol"
)

type ProfileArchive struct {
	home    *os.Root
	entries []string
}

// PrepareProfile checks every selected path before sending any files.
func PrepareProfile(home string, paths []string) (*ProfileArchive, error) {
	home, err := filepath.Abs(home)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	entries, err := profileEntries(root, paths)
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	return &ProfileArchive{home: root, entries: entries}, nil
}

func (a *ProfileArchive) Close() error { return a.home.Close() }

func (c *Client) PushProfile(ctx context.Context, a *ProfileArchive) error {
	if err := c.Require(protocol.CapProfilePush); err != nil {
		return err
	}
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := writeProfileTar(a.home, a.entries, writer)
		_ = writer.CloseWithError(err)
		done <- err
	}()
	err := c.transport.ProfilePush(ctx, reader)
	_ = reader.Close()
	if writeErr := <-done; writeErr != nil && (err == nil || !errors.Is(writeErr, io.ErrClosedPipe)) {
		return writeErr
	}
	return err
}

func profileEntries(home *os.Root, paths []string) ([]string, error) {
	var entries []string
	seen := map[string]bool{}
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(home.Name(), abs)
		if err != nil || !filepath.IsLocal(rel) || rel == "." {
			return nil, fmt.Errorf("profile push path %q must be inside your home directory", p)
		}
		if err := refuseCredentialPath(rel); err != nil {
			return nil, err
		}
		name := ""
		for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
			name = filepath.Join(name, part)
			info, err := home.Lstat(name)
			if err != nil {
				return nil, err
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("profile push does not copy symbolic links: %q", name)
			}
		}
		if err := fs.WalkDir(home.FS(), filepath.ToSlash(rel), func(name string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := refuseCredentialPath(name); err != nil {
				return err
			}
			if !d.IsDir() && !d.Type().IsRegular() {
				return fmt.Errorf("profile push only copies regular files and directories: %q", name)
			}
			if !seen[name] {
				entries = append(entries, name)
				seen[name] = true
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return entries, nil
}

func refuseCredentialPath(name string) error {
	parts := strings.SplitSeq(strings.ToLower(filepath.ToSlash(name)), "/")
	prev := ""
	for part := range parts {
		switch {
		case part == ".ssh", part == ".aws", part == ".gnupg", part == ".netrc", part == ".env", part == ".npmrc", part == ".pypirc",
			strings.HasPrefix(part, ".env."), strings.Contains(part, "credentials"), strings.Contains(part, "token"),
			strings.HasPrefix(part, "id_"), strings.HasSuffix(part, ".pem"), strings.HasSuffix(part, ".key"),
			part == "config.json" && prev == ".docker", part == "hosts.yml" && prev == "gh", part == "auth.json" && prev == ".codex":
			return fmt.Errorf("refusing to push %q: it looks like credentials; sign in inside a Sandbox instead", name)
		}
		prev = part
	}
	return nil
}

func writeProfileTar(home *os.Root, entries []string, out io.Writer) error {
	tw := tar.NewWriter(out)
	for _, name := range entries {
		if err := writeProfileEntry(home, tw, name); err != nil {
			return fmt.Errorf("archive %q: %w", name, err)
		}
	}
	return tw.Close()
}

func writeProfileEntry(home *os.Root, tw *tar.Writer, name string) error {
	f, err := home.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular file or directory")
	}
	h, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return err
	}
	h.Name = name
	if err := tw.WriteHeader(h); err != nil {
		return err
	}
	if info.Mode().IsRegular() {
		_, err = io.CopyN(tw, f, info.Size())
	}
	return err
}
