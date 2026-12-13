// Package docker is the Docker reference Backend: each Sandbox is one Sysbox
// container running its own dockerd (ADR 0001). State lives in container
// labels; a Sandbox's workspace and inner Docker data live under the data
// directory.
package docker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/go-units"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/JeronimoMendes/rsand/internal/daemon"
	"github.com/JeronimoMendes/rsand/internal/registrycache"
	"github.com/JeronimoMendes/rsand/internal/serverconfig"
	"github.com/JeronimoMendes/rsand/protocol"
)

const (
	labelOwner     = "rsand.owner"
	labelName      = "rsand.name"
	labelExpiresAt = "rsand.expires_at"
	labelSource    = "rsand.source"

	sandboxUser = "1000"
	sandboxUID  = 1000
	sandboxHome = "/home/rsand"
	stopTimeout = 60
)

type Config struct {
	// DataDir holds Profiles and each Sandbox's workspace and inner Docker data.
	DataDir   string
	BaseImage string
	Runtime   string
	// RegistryCredentials authenticate pulls of private outer images.
	RegistryCredentials map[string]serverconfig.Credentials
	RegistryMirror      string
	// TmuxBinary is a static tmux, mounted into Sandboxes to run Sessions.
	TmuxBinary string
}

type Backend struct {
	cfg          Config
	docker       *client.Client
	cacheGateway netip.Addr

	profileMu sync.Mutex
	mu        sync.Mutex
	// phase is booting or boot_failed for Sandboxes whose last boot is in
	// progress or failed.
	phase map[string]protocol.SandboxStatus
	// operations excludes concurrent capture and destroy on a Sandbox.
	operations map[string]bool
	templateMu sync.RWMutex
}

func New(cfg Config) (*Backend, error) {
	if cfg.Runtime == "" {
		cfg.Runtime = "sysbox-runc"
	}
	cli, err := client.New(client.FromEnv)
	if err != nil {
		return nil, err
	}
	for _, dir := range []string{"sandboxes", "profiles", "templates"} {
		if err := os.MkdirAll(filepath.Join(cfg.DataDir, dir), 0o700); err != nil {
			return nil, err
		}
	}
	if _, err := os.Stat(cfg.TmuxBinary); err != nil {
		return nil, fmt.Errorf("tmux for Sessions: %w", err)
	}
	if err := os.WriteFile(filepath.Join(cfg.DataDir, "tmux.conf"), tmuxConf, 0o644); err != nil {
		return nil, err
	}
	return &Backend{cfg: cfg, docker: cli, phase: map[string]protocol.SandboxStatus{}, operations: map[string]bool{}}, nil
}

func resourceName(name string) string { return "rsand-" + name }

func (b *Backend) sandboxDir(name string) string {
	return filepath.Join(b.cfg.DataDir, "sandboxes", name)
}

func (b *Backend) prepareProfile(owner string) (string, error) {
	if !filepath.IsLocal(owner) || filepath.Base(owner) != owner || owner == "." {
		return "", fmt.Errorf("invalid Profile owner %q", owner)
	}
	dir := filepath.Join(b.cfg.DataDir, "profiles", owner)
	b.profileMu.Lock()
	defer b.profileMu.Unlock()
	if err := os.Mkdir(dir, 0o700); errors.Is(err, os.ErrExist) {
		return dir, nil
	} else if err != nil {
		return "", err
	}
	if err := os.Chown(dir, sandboxUID, sandboxUID); err != nil {
		return "", errors.Join(err, os.Remove(dir))
	}
	return dir, nil
}

func (b *Backend) CreateSandbox(ctx context.Context, spec daemon.SandboxSpec, progress daemon.Progress) (protocol.Sandbox, error) {
	memory, err := units.RAMInBytes(spec.Resources.Memory)
	if err != nil {
		return protocol.Sandbox{}, fmt.Errorf("memory limit %q: %w", spec.Resources.Memory, err)
	}
	dir := b.sandboxDir(spec.Name)
	// Creating the Sandbox's directory claims its name.
	if err := os.Mkdir(dir, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return protocol.Sandbox{}, protocol.NewError(protocol.ErrNameTaken, "a Sandbox named "+spec.Name+" already exists")
		}
		return protocol.Sandbox{}, err
	}
	progress(protocol.StatusCreating, "")

	fork := spec.Source.Kind() == protocol.SourceFork
	id, err := b.createContainer(ctx, spec, memory, progress)
	if err != nil {
		if fork {
			b.discardForkImage(ctx, spec.Name)
		}
		return protocol.Sandbox{}, errors.Join(err, os.RemoveAll(dir))
	}
	b.setPhase(spec.Name, protocol.StatusBooting)
	if _, err := b.docker.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		b.setPhase(spec.Name, "")
		return protocol.Sandbox{}, errors.Join(err, b.destroy(context.WithoutCancel(ctx), spec.Name, fork))
	}
	err = b.boot(ctx, spec.Name, progress)
	if err != nil && protocol.CodeOf(err) != protocol.ErrBootFailed {
		return protocol.Sandbox{}, errors.Join(err, b.destroy(context.WithoutCancel(ctx), spec.Name, fork))
	}
	s, getErr := b.GetSandbox(ctx, spec.Owner, spec.Name)
	if getErr != nil {
		return s, getErr
	}
	return s, err
}

func (b *Backend) createContainer(ctx context.Context, spec daemon.SandboxSpec, memory int64, progress daemon.Progress) (string, error) {
	dir := b.sandboxDir(spec.Name)
	workspace, dockerData := filepath.Join(dir, "workspace"), filepath.Join(dir, "docker")
	var image string
	source := spec.Source
	switch source.Kind() {
	case protocol.SourceFork:
		image = forkImage(spec.Name)
		commit := client.ContainerCommitOptions{Reference: image, Changes: []string{"LABEL " + labelForkImage + "=true"}}
		if _, err := b.capture(ctx, spec.Owner, source.Fork, dir, commit); err != nil {
			return "", err
		}
	case protocol.SourceTemplate:
		// Keep the Template's image and files until ContainerCreate has used them.
		b.templateMu.RLock()
		defer b.templateMu.RUnlock()
		t, err := b.readTemplate(source.Template)
		if err != nil {
			return "", err
		}
		if err := copyCapturedData(ctx, t.dir, dir); err != nil {
			return "", err
		}
		image = t.image()
	default:
		image = cmp.Or(source.Image, b.cfg.BaseImage)
		source.Image = image
		for _, d := range []string{workspace, dockerData} {
			if err := os.Mkdir(d, 0o755); err != nil {
				return "", err
			}
		}
		if err := os.Chown(workspace, sandboxUID, sandboxUID); err != nil {
			return "", err
		}
		if spec.Source.Image != "" {
			id, err := b.ensureImage(ctx, image, progress)
			if err != nil {
				return "", err
			}
			image = id
		}
	}
	profile, err := b.prepareProfile(spec.Owner)
	if err != nil {
		return "", err
	}

	networkID, err := b.createNetwork(ctx, spec.Name)
	if err != nil {
		return "", err
	}
	pids := int64(4096)
	res, err := b.docker.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: resourceName(spec.Name),
		Config: &container.Config{
			Image:    image,
			Hostname: spec.Name,
			Env:      []string{"HOME=" + sandboxHome},
			Labels: map[string]string{
				labelOwner:     spec.Owner,
				labelName:      spec.Name,
				labelExpiresAt: spec.ExpiresAt.UTC().Format(time.RFC3339),
				labelSource:    source.String(),
				labelForkImage: "", // Do not inherit the marker into later commits.
			},
		},
		HostConfig: &container.HostConfig{
			NetworkMode: container.NetworkMode(resourceName(spec.Name)),
			Runtime:     b.cfg.Runtime,
			ExtraHosts:  []string{registrycache.Host + ":" + b.cacheGateway.String()},
			Mounts: []mount.Mount{
				{Type: mount.TypeBind, Source: workspace, Target: "/workspace"},
				{Type: mount.TypeBind, Source: dockerData, Target: "/var/lib/docker"},
				{Type: mount.TypeBind, Source: profile, Target: sandboxHome},
				{Type: mount.TypeBind, Source: b.cfg.TmuxBinary, Target: tmuxBinPath, ReadOnly: true},
				{Type: mount.TypeBind, Source: filepath.Join(b.cfg.DataDir, "tmux.conf"), Target: tmuxConfPath, ReadOnly: true},
			},
			Resources: container.Resources{
				NanoCPUs:   int64(spec.Resources.CPU) * 1e9,
				Memory:     memory,
				MemorySwap: memory,
				PidsLimit:  &pids,
			},
		},
	})
	if err != nil {
		if cerrdefs.IsConflict(err) {
			err = protocol.NewError(protocol.ErrNameTaken, "a Sandbox named "+spec.Name+" already exists")
		}
		return "", errors.Join(err, b.removeNetwork(context.WithoutCancel(ctx), networkID))
	}
	return res.ID, nil
}

// Restart destroys expired Sandboxes, then boots the rest in the background.
func (b *Backend) Restart(ctx context.Context, log *slog.Logger) error {
	gateway, err := registrycache.Gateway(ctx)
	if err != nil {
		return err
	}
	b.cacheGateway = gateway
	if err := protectHost(ctx, gateway); err != nil {
		return err
	}
	list, err := b.docker.ContainerList(ctx, client.ContainerListOptions{
		All:     true,
		Filters: client.Filters{}.Add("label", labelName),
	})
	if err != nil {
		return err
	}
	b.pruneNetworks(ctx, list.Items, log)
	live := list.Items[:0]
	for _, c := range list.Items {
		name := c.Labels[labelName]
		if b.expiry(name, c.Labels[labelExpiresAt]).After(time.Now()) {
			live = append(live, c)
			continue
		}
		if err := b.destroy(ctx, name, protocol.ParseSource(c.Labels[labelSource]).Kind() == protocol.SourceFork); err != nil {
			log.Error("expire Sandbox before boot", "sandbox", name, "err", err)
		}
	}
	for _, c := range live {
		name := c.Labels[labelName]
		if !b.expiry(name, c.Labels[labelExpiresAt]).After(time.Now()) {
			continue // Restore schedules immediate destruction.
		}
		b.setPhase(name, protocol.StatusBooting)
		go func() {
			if err := b.restart(ctx, name, c.State != container.StateRunning, log); err != nil {
				log.Error("boot", "sandbox", name, "err", err)
			}
		}()
	}
	return nil
}

func (b *Backend) restart(ctx context.Context, name string, start bool, log *slog.Logger) error {
	if start {
		if _, err := b.docker.ContainerStart(ctx, resourceName(name), client.ContainerStartOptions{}); err != nil {
			b.setPhase(name, protocol.StatusBootFailed)
			return err
		}
	}
	return b.boot(ctx, name, func(_ protocol.SandboxStatus, message string) {
		log.Info("boot", "sandbox", name, "progress", message)
	})
}

func (b *Backend) ListSandboxes(ctx context.Context, owner string) ([]protocol.Sandbox, error) {
	return b.list(ctx, labelOwner+"="+owner, true)
}

func (b *Backend) AllSandboxes(ctx context.Context) ([]protocol.Sandbox, error) {
	return b.list(ctx, labelOwner, false)
}

func (b *Backend) list(ctx context.Context, label string, withSize bool) ([]protocol.Sandbox, error) {
	list, err := b.docker.ContainerList(ctx, client.ContainerListOptions{
		All:     true,
		Filters: client.Filters{}.Add("label", label),
	})
	if err != nil {
		return nil, err
	}
	var out []protocol.Sandbox
	for _, c := range list.Items {
		s, err := b.GetSandbox(ctx, c.Labels[labelOwner], c.Labels[labelName])
		if protocol.CodeOf(err) == protocol.ErrNotFound {
			continue
		}
		if err != nil {
			return nil, err
		}
		if withSize {
			s.Size, _ = directorySize(ctx, b.sandboxDir(s.Name))
		}
		out = append(out, s)
	}
	return out, nil
}

func (b *Backend) GetSandbox(ctx context.Context, owner, name string) (protocol.Sandbox, error) {
	c, err := b.inspect(ctx, owner, name)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	s := b.sandbox(c)
	if s.Status == protocol.StatusRunning {
		if sessions, err := b.sessions(ctx, c.ID); err == nil {
			s.Sessions = sessions
		}
	}
	return s, nil
}

func (b *Backend) KillSandbox(ctx context.Context, owner, name string) error {
	c, unlock, err := b.beginSandboxOperation(ctx, owner, name)
	if err != nil {
		return err
	}
	defer unlock()
	if c.State.Paused {
		return sandboxBusy(name)
	}
	return b.destroy(ctx, name, protocol.ParseSource(c.Config.Labels[labelSource]).Kind() == protocol.SourceFork)
}

// ExtendSandbox writes the new Expiry to the Sandbox's data directory, where
// it overrides the immutable label.
func (b *Backend) ExtendSandbox(ctx context.Context, owner, name string, expiresAt time.Time) (protocol.Sandbox, error) {
	c, unlock, err := b.beginSandboxOperation(ctx, owner, name)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	defer unlock()
	if c.State.Paused {
		return protocol.Sandbox{}, sandboxBusy(name)
	}
	if err := os.WriteFile(b.expiresAtFile(name), []byte(expiresAt.UTC().Format(time.RFC3339)), 0o600); err != nil {
		return protocol.Sandbox{}, err
	}
	return b.GetSandbox(ctx, owner, name)
}

func (b *Backend) expiry(name, label string) time.Time {
	if extended, err := os.ReadFile(b.expiresAtFile(name)); err == nil {
		label = string(extended)
	}
	at, _ := time.Parse(time.RFC3339, label)
	return at
}

func (b *Backend) expiresAtFile(name string) string {
	return filepath.Join(b.sandboxDir(name), "expires_at")
}

// destroy removes the Sandbox's container, network and data.
func (b *Backend) destroy(ctx context.Context, name string, fork bool) error {
	timeout := stopTimeout
	_, err := b.docker.ContainerStop(ctx, resourceName(name), client.ContainerStopOptions{Timeout: &timeout})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return err
	}
	_, err = b.docker.ContainerRemove(ctx, resourceName(name), client.ContainerRemoveOptions{Force: true})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return err
	}
	b.setPhase(name, "")
	if fork {
		b.discardForkImage(ctx, name)
	}
	return errors.Join(b.removeSandboxNetwork(ctx, name), os.RemoveAll(b.sandboxDir(name)))
}

func (b *Backend) inspect(ctx context.Context, owner, name string) (container.InspectResponse, error) {
	res, err := b.docker.ContainerInspect(ctx, resourceName(name), client.ContainerInspectOptions{})
	if cerrdefs.IsNotFound(err) {
		return container.InspectResponse{}, protocol.NewError(protocol.ErrNotFound, "no Sandbox named "+name)
	}
	if err != nil {
		return container.InspectResponse{}, err
	}
	if res.Container.Config.Labels[labelOwner] != owner {
		return container.InspectResponse{}, protocol.NewError(protocol.ErrForbidden, "Sandbox "+name+" belongs to another User")
	}
	return res.Container, nil
}

func (b *Backend) setPhase(name string, phase protocol.SandboxStatus) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if phase == "" {
		delete(b.phase, name)
	} else {
		b.phase[name] = phase
	}
}

func (b *Backend) sandbox(c container.InspectResponse) protocol.Sandbox {
	labels := c.Config.Labels
	name := labels[labelName]
	s := protocol.Sandbox{
		ID:       c.ID[:12],
		Name:     name,
		Owner:    labels[labelOwner],
		Status:   b.status(name, c.State),
		Sessions: []protocol.Session{},
	}
	s.CreatedAt, _ = time.Parse(time.RFC3339Nano, c.Created)
	s.ExpiresAt = b.expiry(name, labels[labelExpiresAt])
	s.Source = protocol.ParseSource(labels[labelSource])
	if c.HostConfig != nil {
		s.Resources = protocol.Resources{CPU: int(c.HostConfig.NanoCPUs / 1e9), Memory: formatMemory(c.HostConfig.Memory)}
	}
	return s
}

func (b *Backend) status(name string, state *container.State) protocol.SandboxStatus {
	b.mu.Lock()
	phase := b.phase[name]
	b.mu.Unlock()
	switch {
	case state != nil && state.Status == container.StateRemoving:
		return protocol.StatusDestroying
	case state != nil && state.Paused:
		return protocol.StatusPaused
	case phase != "":
		return phase
	case state == nil || state.Status == container.StateCreated:
		return protocol.StatusCreating
	case state.Running:
		return protocol.StatusRunning
	}
	return protocol.StatusBooting
}

func formatMemory(bytes int64) string {
	for _, u := range []struct {
		suffix string
		size   int64
	}{{"g", units.GiB}, {"m", units.MiB}, {"k", units.KiB}} {
		if bytes >= u.size && bytes%u.size == 0 {
			return fmt.Sprintf("%d%s", bytes/u.size, u.suffix)
		}
	}
	return fmt.Sprint(bytes)
}
