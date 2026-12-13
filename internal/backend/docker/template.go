package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"

	"github.com/JeronimoMendes/rsand/protocol"
)

const snapshotPrefix = ".snapshot-"

type savedTemplate struct {
	protocol.Template
	dir string
}

func (t savedTemplate) image() string {
	return "rsand-template/snapshot:" + strings.TrimPrefix(filepath.Base(t.dir), snapshotPrefix)
}

func (b *Backend) templatesDir() string { return filepath.Join(b.cfg.DataDir, "templates") }

func (b *Backend) readTemplate(name string) (savedTemplate, error) {
	generation, err := os.Readlink(filepath.Join(b.templatesDir(), name))
	if errors.Is(err, os.ErrNotExist) {
		return savedTemplate{}, protocol.NewError(protocol.ErrNotFound, "no Template named "+name)
	}
	if err != nil {
		return savedTemplate{}, err
	}
	if filepath.Base(generation) != generation || !strings.HasPrefix(generation, snapshotPrefix) {
		return savedTemplate{}, fmt.Errorf("invalid snapshot reference for Template %s", name)
	}
	t := savedTemplate{dir: filepath.Join(b.templatesDir(), generation)}
	data, err := os.ReadFile(filepath.Join(t.dir, "template.json"))
	if err != nil {
		return savedTemplate{}, err
	}
	err = json.Unmarshal(data, &t.Template)
	return t, err
}

func (b *Backend) ListTemplates(_ context.Context) ([]protocol.Template, error) {
	b.templateMu.RLock()
	defer b.templateMu.RUnlock()
	entries, err := os.ReadDir(b.templatesDir())
	if err != nil {
		return nil, err
	}
	var templates []protocol.Template
	for _, ent := range entries {
		if ent.Type()&os.ModeSymlink == 0 {
			continue
		}
		t, err := b.readTemplate(ent.Name())
		if err != nil {
			return nil, err
		}
		templates = append(templates, t.Template)
	}
	return templates, nil
}

func (b *Backend) SaveSandbox(ctx context.Context, owner, name, template string, replace bool) (protocol.Template, error) {
	b.templateMu.RLock()
	_, err := b.checkReplacement(owner, template, replace)
	b.templateMu.RUnlock()
	if err != nil {
		return protocol.Template{}, err
	}
	dir, err := os.MkdirTemp(b.templatesDir(), snapshotPrefix)
	if err != nil {
		return protocol.Template{}, err
	}
	t := savedTemplate{dir: dir, Template: protocol.Template{Name: template, Owner: owner}}
	published := false
	defer func() {
		if !published {
			b.discardTemplate(ctx, t)
		}
	}()
	t.Source, err = b.snapshot(ctx, owner, name, t.dir, client.ContainerCommitOptions{Reference: t.image()})
	if err != nil {
		return protocol.Template{}, err
	}
	t.CreatedAt = time.Now().UTC()
	t.Size, err = b.templateSize(ctx, t)
	if err != nil {
		return protocol.Template{}, err
	}
	data, err := json.Marshal(t.Template)
	if err != nil {
		return protocol.Template{}, err
	}
	if err := os.WriteFile(filepath.Join(t.dir, "template.json"), data, 0o600); err != nil {
		return protocol.Template{}, err
	}
	old, err := b.publishTemplate(t, replace)
	if err != nil {
		return protocol.Template{}, err
	}
	published = true
	if old.dir != "" {
		b.discardTemplate(ctx, old)
	}
	return t.Template, nil
}

func (b *Backend) checkReplacement(owner, name string, replace bool) (savedTemplate, error) {
	old, err := b.readTemplate(name)
	switch {
	case protocol.CodeOf(err) == protocol.ErrNotFound:
		return savedTemplate{}, nil
	case err != nil:
		return savedTemplate{}, err
	case old.Owner != owner:
		return savedTemplate{}, protocol.NewError(protocol.ErrNameTaken, "Template "+name+" belongs to another User")
	case !replace:
		return savedTemplate{}, &protocol.Error{Code: protocol.CodeInvalidParams, Message: "Template " + name + " already exists: confirm replacement first"}
	}
	return old, nil
}

func (b *Backend) publishTemplate(t savedTemplate, replace bool) (savedTemplate, error) {
	b.templateMu.Lock()
	defer b.templateMu.Unlock()
	old, err := b.checkReplacement(t.Owner, t.Name, replace)
	if err != nil {
		return savedTemplate{}, err
	}
	// Rename a single pointer so a failed replacement leaves the old image and data visible together.
	link := filepath.Join(t.dir, ".publish")
	if err := os.Symlink(filepath.Base(t.dir), link); err != nil {
		return savedTemplate{}, err
	}
	return old, os.Rename(link, filepath.Join(b.templatesDir(), t.Name))
}

func (b *Backend) DeleteTemplate(ctx context.Context, owner, name string) error {
	t, err := b.unlinkTemplate(owner, name)
	if err != nil {
		return err
	}
	b.discardTemplate(ctx, t)
	return nil
}

func (b *Backend) unlinkTemplate(owner, name string) (savedTemplate, error) {
	b.templateMu.Lock()
	defer b.templateMu.Unlock()
	t, err := b.readTemplate(name)
	if err != nil {
		return savedTemplate{}, err
	}
	if t.Owner != owner {
		return savedTemplate{}, protocol.NewError(protocol.ErrForbidden, "Template "+name+" belongs to another User")
	}
	return t, os.Remove(filepath.Join(b.templatesDir(), name))
}

func (b *Backend) discardTemplate(ctx context.Context, t savedTemplate) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	_, err := b.docker.ImageRemove(ctx, t.image(), client.ImageRemoveOptions{Force: true})
	if cerrdefs.IsNotFound(err) {
		err = nil
	}
	if err := errors.Join(err, os.RemoveAll(t.dir)); err != nil {
		slog.Error("remove Template snapshot", "template", t.Name, "err", err)
	}
}

func (b *Backend) templateSize(ctx context.Context, t savedTemplate) (int64, error) {
	img, err := b.docker.ImageInspect(ctx, t.image())
	if err != nil {
		return 0, err
	}
	out, err := exec.CommandContext(ctx, "du", "-sb", "--", t.dir).CombinedOutput()
	if err != nil {
		return 0, fmt.Errorf("size Template data: %w: %s", err, out)
	}
	bytes, _, _ := strings.Cut(string(out), "\t")
	size, err := strconv.ParseInt(bytes, 10, 64)
	return img.Size + size, err
}
