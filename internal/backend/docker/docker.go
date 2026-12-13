// Package docker is the Docker reference Backend: each Sandbox is one Sysbox
// container running its own dockerd (ADR 0001). State lives in container
// labels; a Sandbox's workspace and inner Docker data live under the data
// directory.
package docker

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/distribution/reference"
	"github.com/docker/go-units"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/registry"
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
	bootTimeout = 90 * time.Second
	bootHook    = "/workspace/.rsand/boot"
)

type Config struct {
	// DataDir holds Profiles and each Sandbox's workspace and inner Docker data.
	DataDir string
	// BaseImage is the image Sandboxes are created from.
	BaseImage string
	// Runtime is the OCI runtime Sandboxes run under.
	Runtime string
	// RegistryCredentials authenticate pulls of private outer images.
	RegistryCredentials map[string]serverconfig.Credentials
	// RegistryMirror is nil for the Host cache, empty to disable mirrors, or an external URL.
	RegistryMirror *string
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
	// operations excludes concurrent snapshot and destroy on a Sandbox.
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

func containerName(name string) string { return "rsand-" + name }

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

	fork := spec.From != ""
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
	image := cmp.Or(spec.Image, b.cfg.BaseImage)
	source := "image:" + image
	switch {
	case spec.From != "":
		image, source = forkImage(spec.Name), "fork:"+spec.From
		commit := client.ContainerCommitOptions{Reference: image, Changes: []string{"LABEL " + labelForkImage + "=true"}}
		if _, err := b.snapshot(ctx, spec.Owner, spec.From, dir, commit); err != nil {
			return "", err
		}
	case spec.Template != "":
		// Keep the Template's image and files until ContainerCreate has used them.
		b.templateMu.RLock()
		defer b.templateMu.RUnlock()
		t, err := b.readTemplate(spec.Template)
		if err != nil {
			return "", err
		}
		if err := copySnapshotData(ctx, t.dir, dir); err != nil {
			return "", err
		}
		image, source = t.image(), "template:"+spec.Template
	default:
		for _, d := range []string{workspace, dockerData} {
			if err := os.Mkdir(d, 0o755); err != nil {
				return "", err
			}
		}
		if err := os.Chown(workspace, sandboxUID, sandboxUID); err != nil {
			return "", err
		}
		if spec.Image != "" {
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
		Name: containerName(spec.Name),
		Config: &container.Config{
			Image:    image,
			Hostname: spec.Name,
			Env:      []string{"HOME=" + sandboxHome},
			Labels: map[string]string{
				labelOwner:     spec.Owner,
				labelName:      spec.Name,
				labelExpiresAt: spec.ExpiresAt.UTC().Format(time.RFC3339),
				labelSource:    source,
				labelForkImage: "", // Do not inherit the marker into later commits.
			},
		},
		HostConfig: &container.HostConfig{
			NetworkMode: container.NetworkMode(networkName(spec.Name)),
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
		if err := b.destroy(ctx, name, strings.HasPrefix(c.Labels[labelSource], "fork:")); err != nil {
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
		if _, err := b.docker.ContainerStart(ctx, containerName(name), client.ContainerStartOptions{}); err != nil {
			b.setPhase(name, "")
			return err
		}
	}
	return b.boot(ctx, name, func(_ protocol.SandboxStatus, message string) {
		log.Info("boot", "sandbox", name, "progress", message)
	})
}

// boot runs on every start of a Sandbox: it starts the inner dockerd, then
// the boot hook. A failing hook leaves the Sandbox boot_failed but alive.
func (b *Backend) boot(ctx context.Context, name string, progress daemon.Progress) error {
	b.setPhase(name, protocol.StatusBooting)
	progress(protocol.StatusBooting, "starting Docker")
	err := b.startDocker(ctx, containerName(name))
	if err == nil {
		err = b.runHook(ctx, containerName(name), progress)
	}
	if protocol.CodeOf(err) == protocol.ErrBootFailed {
		b.setPhase(name, protocol.StatusBootFailed)
	} else {
		b.setPhase(name, "")
	}
	return err
}

// runHook runs the boot hook as the Sandbox user, if it is executable, and
// reports each line of its output as progress.
func (b *Backend) runHook(ctx context.Context, id string, progress daemon.Progress) error {
	ex, err := b.docker.ExecCreate(ctx, id, client.ExecCreateOptions{
		User:         sandboxUser,
		WorkingDir:   "/workspace",
		Cmd:          []string{"sh", "-c", "[ -x " + bootHook + " ] || exit 0; exec " + bootHook},
		AttachStdout: true,
		AttachStderr: true,
	})
	if err != nil {
		return err
	}
	att, err := b.docker.ExecAttach(ctx, ex.ID, client.ExecAttachOptions{})
	if err != nil {
		return err
	}
	defer att.Close()
	pr, pw := io.Pipe()
	go func() {
		_, err := stdcopy.StdCopy(pw, pw, att.Reader)
		pw.CloseWithError(err)
	}()
	lines := bufio.NewScanner(pr)
	for lines.Scan() {
		progress(protocol.StatusBooting, lines.Text())
	}
	if err := lines.Err(); err != nil {
		return err
	}
	ins, err := b.docker.ExecInspect(ctx, ex.ID, client.ExecInspectOptions{})
	if err != nil {
		return err
	}
	if ins.ExitCode != 0 {
		return protocol.NewError(protocol.ErrBootFailed, fmt.Sprintf("the boot hook exited %d", ins.ExitCode))
	}
	return nil
}

// ensureImage resolves an explicit image to its ID so ContainerCreate uses the image we checked.
func (b *Backend) ensureImage(ctx context.Context, image string, progress daemon.Progress) (string, error) {
	ins, err := b.docker.ImageInspect(ctx, image)
	if cerrdefs.IsNotFound(err) {
		if err := b.pullImage(ctx, image, progress); err != nil {
			return "", err
		}
		ins, err = b.docker.ImageInspect(ctx, image)
	}
	if err != nil {
		return "", err
	}
	if ins.Config != nil && ins.Config.Labels[labelForkImage] == "true" {
		return "", protocol.NewError(protocol.ErrUnsupported, "a Fork snapshot cannot be used as an image")
	}
	return ins.ID, nil
}

// Pull errors stay in the Server's logs: they may name registry or Host detail.
func (b *Backend) pullImage(ctx context.Context, image string, progress daemon.Progress) error {
	progress(protocol.StatusCreating, "pulling "+image)
	pullFailed := protocol.NewError(protocol.ErrImagePullFailed, "could not pull image "+image)
	auth, err := b.registryAuth(image)
	if err != nil {
		return errors.Join(pullFailed, err)
	}
	pull, err := b.docker.ImagePull(ctx, image, client.ImagePullOptions{RegistryAuth: auth})
	if err == nil {
		err = pull.Wait(ctx)
	}
	if err != nil {
		return errors.Join(pullFailed, err)
	}
	return nil
}

func (b *Backend) registryAuth(image string) (string, error) {
	ref, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return "", err
	}
	domain := reference.Domain(ref)
	cred, ok := b.cfg.RegistryCredentials[domain]
	if !ok {
		return "", nil
	}
	buf, err := json.Marshal(registry.AuthConfig{Username: cred.Username, Password: cred.Password, ServerAddress: domain})
	return base64.URLEncoding.EncodeToString(buf), err
}

// startDocker starts the Sandbox's inner dockerd, unless it is already up,
// and waits until the Sandbox user can reach it. A committed image may contain
// stale pid files and containerd task directories.
func (b *Backend) startDocker(ctx context.Context, id string) error {
	if err := b.configureRegistryMirror(ctx, id); err != nil {
		return err
	}
	if _, err := b.exec(ctx, id, sandboxUser, "docker", "info"); err == nil {
		_, err = b.exec(ctx, id, "0", "sh", "-c", "kill -HUP $(cat /var/run/docker.pid)")
		return err
	}
	ex, err := b.docker.ExecCreate(ctx, id, client.ExecCreateOptions{
		User: "0",
		Cmd: []string{"sh", "-c", "rm -rf /var/run/docker && rm -f /var/run/docker.pid /var/run/docker.sock && " +
			"exec dockerd >/var/log/dockerd.log 2>&1"},
	})
	if err != nil {
		return err
	}
	if _, err := b.docker.ExecStart(ctx, ex.ID, client.ExecStartOptions{Detach: true}); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, bootTimeout)
	defer cancel()
	for {
		out, err := b.exec(ctx, id, sandboxUser, "docker", "info")
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			log, _ := b.exec(context.WithoutCancel(ctx), id, "0", "tail", "-n", "20", "/var/log/dockerd.log")
			return fmt.Errorf("inner dockerd did not start: %w\n%s\n%s", err, out, log)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (b *Backend) configureRegistryMirror(ctx context.Context, id string) error {
	raw, err := b.exec(ctx, id, "0", "sh", "-c", "mkdir -p /etc/docker; [ ! -f /etc/docker/daemon.json ] || cat /etc/docker/daemon.json")
	if err != nil {
		return err
	}
	config := map[string]any{}
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &config); err != nil {
			return fmt.Errorf("inner daemon.json: %w", err)
		}
		if config == nil {
			config = map[string]any{}
		}
	}
	switch {
	case b.cfg.RegistryMirror == nil:
		config["registry-mirrors"] = []string{registrycache.Mirror}
	case *b.cfg.RegistryMirror == "":
		delete(config, "registry-mirrors")
	default:
		config["registry-mirrors"] = []string{*b.cfg.RegistryMirror}
	}
	data, err := json.Marshal(config)
	if err != nil {
		return err
	}
	_, err = b.exec(ctx, id, "0", "sh", "-c", `printf '%s\n' "$1" >/etc/docker/daemon.json`, "sh", string(data))
	return err
}

// exec runs cmd in container id as user and returns its combined output,
// failing if it exits non-zero.
func (b *Backend) exec(ctx context.Context, id, user string, cmd ...string) (string, error) {
	return b.run(ctx, id, client.ExecCreateOptions{User: user, Cmd: cmd})
}

func (b *Backend) run(ctx context.Context, id string, opts client.ExecCreateOptions) (string, error) {
	opts.AttachStdout, opts.AttachStderr = true, true
	cmd := opts.Cmd
	ex, err := b.docker.ExecCreate(ctx, id, opts)
	if err != nil {
		return "", err
	}
	att, err := b.docker.ExecAttach(ctx, ex.ID, client.ExecAttachOptions{})
	if err != nil {
		return "", err
	}
	defer att.Close()
	var out bytes.Buffer
	if _, err := stdcopy.StdCopy(&out, &out, att.Reader); err != nil {
		return out.String(), err
	}
	ins, err := b.docker.ExecInspect(ctx, ex.ID, client.ExecInspectOptions{})
	if err != nil {
		return out.String(), err
	}
	if ins.ExitCode != 0 {
		return out.String(), fmt.Errorf("%s exited %d", strings.Join(cmd, " "), ins.ExitCode)
	}
	return out.String(), nil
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
	return b.destroy(ctx, name, strings.HasPrefix(c.Config.Labels[labelSource], "fork:"))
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

func (b *Backend) DialSandbox(ctx context.Context, owner, name string, port int) (net.Conn, error) {
	c, err := b.inspect(ctx, owner, name)
	if err != nil {
		return nil, err
	}
	if b.status(name, c.State) == protocol.StatusPaused {
		return nil, sandboxBusy(name)
	}
	var addr netip.Addr
	if c.NetworkSettings != nil {
		networks := c.NetworkSettings.Networks
		if n := networks[networkName(name)]; n != nil {
			addr = n.IPAddress
		} else {
			for _, n := range networks {
				if n != nil && n.IPAddress.IsValid() {
					addr = n.IPAddress
					break
				}
			}
		}
	}
	if !addr.IsValid() {
		return nil, protocol.NewError(protocol.ErrBusy, name+" isn't running")
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", netip.AddrPortFrom(addr, uint16(port)).String())
	if err != nil {
		return nil, protocol.NewError(protocol.ErrNotFound, fmt.Sprintf("nothing is listening on port %d in %s", port, name))
	}
	return conn, nil
}

// ListServices names each inner container by its compose service, or else
// its container name.
func (b *Backend) ListServices(ctx context.Context, owner, name string) ([]protocol.Service, error) {
	sandbox, err := b.inspect(ctx, owner, name)
	if err != nil {
		return nil, err
	}
	if b.status(name, sandbox.State) == protocol.StatusPaused {
		return nil, sandboxBusy(name)
	}
	out, err := b.exec(ctx, sandbox.ID, sandboxUser, "sh", "-c", `ids=$(docker ps -q) && { [ -z "$ids" ] || docker container inspect $ids; }`)
	if err != nil {
		return nil, protocol.NewError(protocol.ErrBusy, "can't reach Docker in "+name)
	}
	var containers []struct {
		Name   string
		Config struct {
			Labels map[string]string
		}
		NetworkSettings struct {
			Ports map[string][]struct{ HostPort string }
		}
	}
	if strings.TrimSpace(out) != "" {
		if err := json.Unmarshal([]byte(out), &containers); err != nil {
			return nil, err
		}
	}
	ports := map[string][]int{}
	for _, c := range containers {
		svc := cmp.Or(c.Config.Labels["com.docker.compose.service"], strings.TrimPrefix(c.Name, "/"))
		for port, bindings := range c.NetworkSettings.Ports {
			if !strings.HasSuffix(port, "/tcp") {
				continue
			}
			for _, bind := range bindings {
				if p, err := strconv.Atoi(bind.HostPort); err == nil && p > 0 && p <= 65535 && !slices.Contains(ports[svc], p) {
					ports[svc] = append(ports[svc], p)
				}
			}
		}
	}
	var services []protocol.Service
	for _, svc := range slices.Sorted(maps.Keys(ports)) {
		slices.Sort(ports[svc])
		services = append(services, protocol.Service{Name: svc, Ports: ports[svc]})
	}
	return services, nil
}

// destroy removes the Sandbox's container, network and data.
func (b *Backend) destroy(ctx context.Context, name string, fork bool) error {
	timeout := stopTimeout
	_, err := b.docker.ContainerStop(ctx, containerName(name), client.ContainerStopOptions{Timeout: &timeout})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return err
	}
	_, err = b.docker.ContainerRemove(ctx, containerName(name), client.ContainerRemoveOptions{Force: true})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return err
	}
	if fork {
		b.discardForkImage(ctx, name)
	}
	return errors.Join(b.removeSandboxNetwork(ctx, name), os.RemoveAll(b.sandboxDir(name)))
}

func (b *Backend) inspect(ctx context.Context, owner, name string) (container.InspectResponse, error) {
	res, err := b.docker.ContainerInspect(ctx, containerName(name), client.ContainerInspectOptions{})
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
	if kind, ref, ok := strings.Cut(labels[labelSource], ":"); ok {
		switch kind {
		case "image":
			s.Source.Image = ref
		case "template":
			s.Source.Template = ref
		case "fork":
			s.Source.Fork = ref
		}
	}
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
	case state == nil || state.Status == container.StateCreated:
		return protocol.StatusCreating
	case state.Status == container.StateRemoving:
		return protocol.StatusDestroying
	case state.Paused:
		return protocol.StatusPaused
	case state.Running && phase != "":
		return phase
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
