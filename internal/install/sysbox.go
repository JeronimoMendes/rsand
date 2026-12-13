package install

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Docker's built-in local address pools, used when daemon.json doesn't specify any.
const defaultDockerPools = `[
  {"base":"172.17.0.0/16","size":16},
  {"base":"172.18.0.0/16","size":16},
  {"base":"172.19.0.0/16","size":16},
  {"base":"172.20.0.0/14","size":16},
  {"base":"172.24.0.0/14","size":16},
  {"base":"172.28.0.0/14","size":16},
  {"base":"192.168.0.0/16","size":20}
]`

// Pin Docker's current network settings so Sysbox's postinst only reloads Docker.
func pinRunningDockerNetwork(ctx context.Context) error {
	running, err := output(ctx, "docker", "ps", "-q")
	if err != nil || running == "" {
		return err
	}
	const path = "/etc/docker/daemon.json"
	cfg := make(map[string]json.RawMessage)
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(bytes.TrimSpace(data)) != 0 {
		if err := json.Unmarshal(data, &cfg); err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		if cfg == nil {
			return fmt.Errorf("%s must contain a JSON object", path)
		}
	}

	changed := false
	if bip := string(cfg["bip"]); bip == "" || bip == `""` {
		bridge, err := liveDockerBridge(ctx)
		if err != nil {
			return err
		}
		cfg["bip"] = json.RawMessage(`"` + bridge.String() + `"`)
		changed = true
	}
	var pools []json.RawMessage
	if raw := cfg["default-address-pools"]; raw != nil {
		if err := json.Unmarshal(raw, &pools); err != nil {
			return fmt.Errorf("read Docker default-address-pools: %w", err)
		}
	}
	if len(pools) == 0 {
		cfg["default-address-pools"] = json.RawMessage(defaultDockerPools)
		changed = true
	}
	if !changed {
		return nil
	}
	data, err = json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll("/etc/docker", 0o755); err != nil {
		return err
	}
	_, err = replaceFile(path, append(data, '\n'), 0o600)
	return err
}

func liveDockerBridge(ctx context.Context) (netip.Prefix, error) {
	ipam, err := output(ctx, "docker", "network", "inspect", "--format", `{{range .IPAM.Config}}{{println .Gateway .Subnet}}{{end}}`, "bridge")
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("inspect Docker's default bridge: %w", err)
	}
	for line := range strings.Lines(ipam) {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		ip, ipErr := netip.ParseAddr(fields[0])
		subnet, subnetErr := netip.ParsePrefix(fields[1])
		if ipErr == nil && subnetErr == nil && ip.Is4() && subnet.Contains(ip) {
			return netip.PrefixFrom(ip, subnet.Bits()), nil
		}
	}
	return netip.Prefix{}, errors.New("no IPv4 address on Docker's default bridge")
}

func configureSysboxAppArmor(ctx context.Context, o Options) error {
	const profile = "/etc/apparmor.d/fusermount3"
	const local = "/etc/apparmor.d/local/fusermount3"
	main, err := os.ReadFile(profile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(strings.Split(string(main), "\n"), includesLocalFuseProfile) {
		return nil
	}

	current, err := os.ReadFile(local)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	lines := strings.Split(string(current), "\n")
	var additions string
	for _, rule := range []string{
		"mount fstype=@{fuse_types} options=(nosuid,nodev,rw) -> /var/lib/sysboxfs/**/,",
		"umount /var/lib/sysboxfs/**/,",
	} {
		if !slices.ContainsFunc(lines, func(line string) bool { return strings.TrimSpace(line) == rule }) {
			additions += rule + "\n"
		}
	}
	if additions != "" {
		if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
			return err
		}
		if len(current) > 0 && current[len(current)-1] != '\n' {
			additions = "\n" + additions
		}
		f, err := os.OpenFile(local, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
		if err != nil {
			return err
		}
		_, err = f.WriteString(additions)
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	return command(ctx, o, "apparmor_parser", "-r", "-T", profile).Run()
}

func includesLocalFuseProfile(line string) bool {
	fields := strings.Fields(line)
	if len(fields) < 2 || (fields[0] != "include" && fields[0] != "#include") {
		return false
	}
	target := fields[1]
	if len(fields) >= 4 && fields[1] == "if" && fields[2] == "exists" {
		target = fields[3]
	}
	return target == "<local/fusermount3>" || target == `"local/fusermount3"` || target == `"/etc/apparmor.d/local/fusermount3"`
}
