// Package install sets up an Ubuntu/Debian Host as a Docker reference Server.
// Every step is safe to re-run.
package install

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/JeronimoMendes/rsand/image/base"
	"github.com/JeronimoMendes/rsand/image/tmux"
	"github.com/JeronimoMendes/rsand/internal/registrycache"
	"github.com/JeronimoMendes/rsand/internal/serverconfig"
	"github.com/JeronimoMendes/rsand/internal/version"
)

const (
	Group          = "rsand"
	localBaseImage = "rsand/base:latest"
	DataDir        = "/var/lib/rsand"
	Socket         = "/run/rsand/rsand.sock"
	TmuxBinary     = "/usr/lib/rsand/tmux"
	sysboxVersion  = "0.7.2"
	binDir         = "/usr/local/bin"
	serverPath     = binDir + "/rsand-server"
	unitPath       = "/etc/systemd/system/rsand-serverd.service"
	registryUnit   = "/etc/systemd/system/" + registrycache.Host + ".service"
)

var BaseImage = baseImage(version.Version)

func baseImage(v string) string {
	if v == "dev" {
		return localBaseImage
	}
	return "ghcr.io/jeronimomendes/rsand-base:" + v
}

type Options struct {
	// XFSSize sizes the loop-backed XFS file that backs DataDir when its
	// filesystem lacks reflinks. Empty means ask through Prompt, if set.
	XFSSize string
	// Prompt asks a question with a default answer; nil when not interactive.
	Prompt func(question, def string) (string, error)
	Out    io.Writer
}

func Run(ctx context.Context, o Options) error {
	if os.Geteuid() != 0 {
		return errors.New("install must run as root")
	}
	if !debianLike() {
		return errors.New("install supports Ubuntu and Debian Hosts only")
	}
	server, daemon, err := serverBinaries()
	if err != nil {
		return err
	}
	steps := []struct {
		name string
		run  func(context.Context, Options) error
	}{
		{"Docker", installDocker},
		{"Sysbox", installSysbox},
		{"the " + Group + " group", createGroup},
		{"the config directory", createConfigDir},
		{"the data directory", createDataDir},
		{"the Base Image", installBaseImage},
		{"the inner Docker cache", func(ctx context.Context, o Options) error {
			changed, err := replaceFile(serverPath, server, 0o755)
			if err != nil {
				return err
			}
			return installRegistryCache(ctx, o, changed)
		}},
		{"tmux for Sessions", installTmux},
		{"the rsand-serverd service", func(ctx context.Context, o Options) error {
			return installService(ctx, o, daemon)
		}},
	}
	for _, s := range steps {
		_, _ = fmt.Fprintf(o.Out, "==> %s\n", s.name)
		if err := s.run(ctx, o); err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
	}
	if user := os.Getenv("SUDO_USER"); user != "" && user != "root" {
		if err := command(ctx, o, "usermod", "-aG", Group, "--", user).Run(); err != nil {
			return fmt.Errorf("add %s to the %s group: %w", user, Group, err)
		}
		_, _ = fmt.Fprintf(o.Out, "%s is in the %s group. Log out and back in to use rsand.\n", user, Group)
	}
	_, _ = fmt.Fprintf(o.Out, "rsand Server installed. Add Users with: usermod -aG %s <user>\n", Group)
	return nil
}

func debianLike() bool {
	release, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(release)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		if key == "ID" || key == "ID_LIKE" {
			for _, id := range strings.Fields(strings.Trim(value, `"`)) {
				if id == "debian" || id == "ubuntu" {
					return true
				}
			}
		}
	}
	return false
}

func installDocker(ctx context.Context, o Options) error {
	if _, err := exec.LookPath("docker"); err != nil {
		script, err := download(ctx, "https://get.docker.com")
		if err != nil {
			return err
		}
		cmd := command(ctx, o, "sh")
		cmd.Stdin = bytes.NewReader(script)
		if err := cmd.Run(); err != nil {
			return err
		}
	}
	return command(ctx, o, "systemctl", "start", "docker").Run()
}

func installSysbox(ctx context.Context, o Options) error {
	if v, _ := output(ctx, "dpkg-query", "-W", "-f=${db:Status-Status} ${Version}", "sysbox-ce"); v != "installed "+sysboxVersion+".linux" {
		arch, err := output(ctx, "dpkg", "--print-architecture")
		if err != nil {
			return err
		}
		deb, err := download(ctx, fmt.Sprintf("https://github.com/nestybox/sysbox/releases/download/v%[1]s/sysbox-ce_%[1]s.linux_%[2]s.deb", sysboxVersion, arch))
		if err != nil {
			return err
		}
		dir, err := os.MkdirTemp("", "sysbox")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		path, err := filepath.Abs(filepath.Join(dir, "sysbox.deb"))
		if err != nil {
			return err
		}
		if err := os.WriteFile(path, deb, 0o644); err != nil {
			return err
		}
		if err := command(ctx, o, "apt-get", "update").Run(); err != nil {
			return err
		}
		deps := command(ctx, o, "apt-get", "satisfy", "-y", "--no-remove", "jq, debconf, fuse, lsb-release, rsync, iptables")
		deps.Env = append(deps.Env, "NEEDRESTART_MODE=l")
		if err := deps.Run(); err != nil {
			return err
		}
		if err := pinRunningDockerNetwork(ctx); err != nil {
			return err
		}
		if err := command(ctx, o, "dpkg", "-i", path).Run(); err != nil {
			return err
		}
	}
	runtimes, err := output(ctx, "docker", "info", "--format", "{{json .Runtimes}}")
	if err != nil || !strings.Contains(runtimes, "sysbox-runc") {
		return errors.Join(errors.New("docker doesn't list the sysbox-runc runtime"), err)
	}
	return configureSysboxAppArmor(ctx, o)
}

func createGroup(ctx context.Context, o Options) error {
	return command(ctx, o, "groupadd", "-f", Group).Run()
}

// Leave server.yaml untouched; a missing file means all defaults.
func createConfigDir(context.Context, Options) error {
	dir := filepath.Dir(serverconfig.DefaultPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	if err := os.Chown(dir, 0, 0); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

func createDataDir(ctx context.Context, o Options) error {
	if err := os.MkdirAll(DataDir, 0o700); err != nil {
		return err
	}
	if err := prepareDataFilesystem(ctx, o); err != nil {
		return err
	}
	return os.MkdirAll(filepath.Join(DataDir, "profiles"), 0o700)
}

func prepareDataFilesystem(ctx context.Context, o Options) error {
	fstab, err := os.ReadFile("/etc/fstab")
	if err != nil {
		return err
	}
	for line := range strings.Lines(string(fstab)) {
		fields := strings.Fields(line)
		if len(fields) >= 2 && !strings.HasPrefix(fields[0], "#") && fields[1] == DataDir {
			if exec.CommandContext(ctx, "mountpoint", "-q", DataDir).Run() != nil {
				if err := requireEmptyDataDir(); err != nil {
					return err
				}
				if err := command(ctx, o, "mount", DataDir).Run(); err != nil {
					return err
				}
			}
			break
		}
	}
	if reflinks(ctx) {
		return nil
	}
	size := o.XFSSize
	if size == "" && o.Prompt != nil && requireEmptyDataDir() == nil && !dataDirMounted(ctx) {
		answer, err := o.Prompt(fmt.Sprintf("%s lacks reflinks. Back it with a loop-mounted XFS file? Size, or \"no\"", DataDir), suggestedSize())
		if err != nil {
			return err
		}
		size = answer
	}
	if size == "" || size == "no" {
		_, _ = fmt.Fprintf(o.Out, "%s lacks reflinks; Templates and Forks will be full copies. XFS is optional (--xfs-size, while the data directory is empty).\n", DataDir)
		return nil
	}
	return mountXFS(ctx, o, size)
}

func reflinks(ctx context.Context) bool {
	f, err := os.CreateTemp(DataDir, ".reflink-")
	if err != nil {
		return false
	}
	_, _ = f.WriteString("x")
	_ = f.Close()
	clone := f.Name() + ".clone"
	defer func() { _ = os.Remove(f.Name()); _ = os.Remove(clone) }()
	return exec.CommandContext(ctx, "cp", "--reflink=always", f.Name(), clone).Run() == nil
}

func suggestedSize() string {
	var st syscall.Statfs_t
	if err := syscall.Statfs(DataDir, &st); err != nil {
		return "20G"
	}
	return fmt.Sprintf("%dG", max(1, uint64(st.Bavail)*uint64(st.Bsize)/2>>30))
}

func dataDirMounted(ctx context.Context) bool {
	return exec.CommandContext(ctx, "mountpoint", "-q", DataDir).Run() == nil
}

func requireEmptyDataDir() error {
	entries, err := os.ReadDir(DataDir)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("%s is not empty; refusing to mount over existing data", DataDir)
	}
	return nil
}

// mountXFS backs the data directory with a sparse, loop-mounted XFS file (ADR 0004).
func mountXFS(ctx context.Context, o Options, size string) error {
	if dataDirMounted(ctx) {
		return fmt.Errorf("%s is already a mount point", DataDir)
	}
	if err := requireEmptyDataDir(); err != nil {
		return err
	}
	if _, err := exec.LookPath("mkfs.xfs"); err != nil {
		if err := command(ctx, o, "apt-get", "update").Run(); err != nil {
			return err
		}
		if err := command(ctx, o, "apt-get", "install", "-y", "xfsprogs").Run(); err != nil {
			return err
		}
	}
	img := DataDir + ".xfs"
	f, err := os.OpenFile(img, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return errors.Join(err, os.Remove(img))
	}
	if err := command(ctx, o, "truncate", "-s", size, img).Run(); err != nil {
		return errors.Join(err, os.Remove(img))
	}
	if err := command(ctx, o, "mkfs.xfs", "-q", "-m", "reflink=1", img).Run(); err != nil {
		return errors.Join(err, os.Remove(img))
	}
	if err := command(ctx, o, "mount", "-o", "loop,discard", img, DataDir).Run(); err != nil {
		return errors.Join(err, os.Remove(img))
	}
	if err := os.Chmod(DataDir, 0o700); err != nil {
		return err
	}
	if !reflinks(ctx) {
		return fmt.Errorf("%s still lacks reflinks after mounting %s", DataDir, img)
	}
	fstab, err := os.OpenFile("/etc/fstab", os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(fstab, "\n%s %s xfs loop,discard 0 0\n", img, DataDir)
	return errors.Join(err, fstab.Close())
}

// Development builds use the local Base Image; releases pull the matching GHCR tag.
func installBaseImage(ctx context.Context, o Options) error {
	if version.Version != "dev" {
		return command(ctx, o, "docker", "pull", BaseImage).Run()
	}
	return buildImage(ctx, o, base.Context, "-t", localBaseImage)
}

const registryService = `[Unit]
Description=rsand inner Docker registry cache
Requires=docker.service
After=docker.service
RequiresMountsFor=` + DataDir + `

[Service]
ExecStartPre=-/usr/bin/docker rm -f ` + registrycache.Container + `
ExecStart=/usr/bin/docker run --rm --name ` + registrycache.Container + ` -p %s:` + registrycache.Port + `:` + registrycache.ProxyPort + ` -v ` + DataDir + `/registry:/var/lib/registry -v ` + serverPath + `:/rsand-server:ro -e REGISTRY_HTTP_ADDR=` + registrycache.Registry + ` -e REGISTRY_PROXY_REMOTEURL=https://registry-1.docker.io --entrypoint /rsand-server registry:2 registry-proxy
ExecStop=/usr/bin/docker stop ` + registrycache.Container + `
Restart=always

[Install]
WantedBy=multi-user.target
`

func installRegistryCache(ctx context.Context, o Options, serverChanged bool) error {
	gateway, err := registrycache.Gateway(ctx)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(DataDir, "registry"), 0o700); err != nil {
		return err
	}
	if err := command(ctx, o, "docker", "pull", "registry:2").Run(); err != nil {
		return err
	}
	changed, err := replaceFile(registryUnit, fmt.Appendf(nil, registryService, gateway), 0o644)
	if err != nil {
		return err
	}
	action := "start"
	if changed && command(ctx, o, "systemctl", "is-active", "--quiet", registrycache.Host).Run() == nil {
		if err := command(ctx, o, "systemctl", "stop", registrycache.Host).Run(); err != nil {
			return err
		}
	}
	if serverChanged {
		action = "restart"
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "--quiet", registrycache.Host}, {action, registrycache.Host}} {
		if err := command(ctx, o, "systemctl", args...).Run(); err != nil {
			return err
		}
	}
	return nil
}

func installTmux(ctx context.Context, o Options) error {
	dir, err := os.MkdirTemp("", "rsand-tmux")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := buildImage(ctx, o, tmux.Context, "-o", "type=local,dest="+dir); err != nil {
		return err
	}
	bin, err := os.ReadFile(filepath.Join(dir, "tmux"))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(TmuxBinary), 0o755); err != nil {
		return err
	}
	_, err = replaceFile(TmuxBinary, bin, 0o755)
	return err
}

func buildImage(ctx context.Context, o Options, source fs.FS, args ...string) error {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.AddFS(source); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	argv := append(append([]string{"build", "-q"}, args...), "-")
	cmd := command(ctx, o, "docker", argv...)
	cmd.Stdin = &buf
	cmd.Stdout = io.Discard
	return cmd.Run()
}

func serverBinaries() (server, daemon []byte, err error) {
	self, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return nil, nil, err
	}
	server, err = os.ReadFile(self)
	if err != nil {
		return nil, nil, err
	}
	daemon, err = os.ReadFile(filepath.Join(filepath.Dir(self), "rsand-serverd"))
	if err != nil {
		return nil, nil, fmt.Errorf("rsand-serverd must sit next to rsand-server: %w", err)
	}
	return server, daemon, nil
}

const unit = `[Unit]
Description=rsand Server daemon
Requires=docker.service
After=docker.service
RequiresMountsFor=` + DataDir + `

[Service]
ExecStart=` + binDir + `/rsand-serverd
RuntimeDirectory=rsand
Restart=on-failure

[Install]
WantedBy=multi-user.target
`

func installService(ctx context.Context, o Options, daemon []byte) error {
	daemonChanged, err := replaceFile(filepath.Join(binDir, "rsand-serverd"), daemon, 0o755)
	if err != nil {
		return err
	}
	unitChanged, err := replaceFile(unitPath, []byte(unit), 0o644)
	if err != nil {
		return err
	}
	action := "start"
	if daemonChanged || unitChanged {
		action = "restart"
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "--quiet", "rsand-serverd"}, {action, "rsand-serverd"}} {
		if err := command(ctx, o, "systemctl", args...).Run(); err != nil {
			return err
		}
	}
	for range 100 {
		if conn, err := net.Dial("unix", Socket); err == nil {
			return conn.Close()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return fmt.Errorf("rsand-serverd isn't listening on %s; see journalctl -u rsand-serverd", Socket)
}

// replaceFile uses rename so a running executable is never modified in place.
func replaceFile(path string, data []byte, mode fs.FileMode) (bool, error) {
	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, data) {
		return false, os.Chmod(path, mode)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".rsand-install-*")
	if err != nil {
		return false, err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if err := errors.Join(err, f.Chmod(mode), f.Close()); err != nil {
		return false, err
	}
	return true, os.Rename(f.Name(), path)
}

func command(ctx context.Context, o Options, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = o.Out, o.Out
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	return cmd
}

func output(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return strings.TrimSpace(string(out)), err
}

func download(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, res.Status)
	}
	return io.ReadAll(res.Body)
}
