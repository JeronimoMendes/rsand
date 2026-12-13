package docker

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"os/exec"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

const (
	bridgePrefix = "rsb-"
	labelNetwork = "rsand.sandbox"
)

func networkName(name string) string { return "rsand-" + name }

func (b *Backend) createNetwork(ctx context.Context, name string) (string, error) {
	hash := sha256.Sum256([]byte(name))
	n, err := b.docker.NetworkCreate(ctx, networkName(name), client.NetworkCreateOptions{
		Driver:     "bridge",
		EnableIPv6: new(false),
		Options: map[string]string{
			"com.docker.network.bridge.name":       fmt.Sprintf("%s%x", bridgePrefix, hash[:5]),
			"com.docker.network.bridge.enable_icc": "false",
		},
		Labels: map[string]string{labelNetwork: name},
	})
	return n.ID, err
}

func (b *Backend) removeSandboxNetwork(ctx context.Context, name string) error {
	n, err := b.docker.NetworkInspect(ctx, networkName(name), client.NetworkInspectOptions{})
	if cerrdefs.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if n.Network.Labels[labelNetwork] != name {
		return nil
	}
	return b.removeNetwork(ctx, n.Network.ID)
}

func (b *Backend) removeNetwork(ctx context.Context, id string) error {
	_, err := b.docker.NetworkRemove(ctx, id, client.NetworkRemoveOptions{})
	if cerrdefs.IsNotFound(err) {
		return nil
	}
	return err
}

func (b *Backend) pruneNetworks(ctx context.Context, sandboxes []container.Summary, log *slog.Logger) {
	list, err := b.docker.NetworkList(ctx, client.NetworkListOptions{Filters: client.Filters{}.Add("label", labelNetwork)})
	if err != nil {
		log.Warn("list Sandbox networks", "err", err)
		return
	}
	live := make(map[string]bool, len(sandboxes))
	for _, c := range sandboxes {
		live[c.Labels[labelName]] = true
	}
	for _, n := range list.Items {
		name := n.Labels[labelNetwork]
		if !live[name] && n.Name == networkName(name) {
			if err := b.removeNetwork(ctx, n.ID); err != nil {
				log.Warn("remove orphaned Sandbox network", "sandbox", name, "err", err)
			}
		}
	}
}

func protectHost(ctx context.Context) error {
	// Docker filters forwarded traffic, not traffic destined for the Host.
	// Keep replies to Host-initiated connections (including dial) working.
	rules := [][]string{
		{"INPUT", "-i", bridgePrefix + "+", "-m", "conntrack", "!", "--ctstate", "ESTABLISHED,RELATED", "-j", "REJECT"},
		{"INPUT", "-i", bridgePrefix + "+", "-p", "tcp", "--dport", "15000", "-j", "ACCEPT"},
	}
	for _, tool := range []string{"iptables", "ip6tables"} {
		for _, args := range rules {
			if exec.CommandContext(ctx, tool, append([]string{"-w", "-C"}, args...)...).Run() == nil {
				continue
			}
			if out, err := exec.CommandContext(ctx, tool, append([]string{"-w", "-I"}, args...)...).CombinedOutput(); err != nil {
				return fmt.Errorf("protect Host with %s: %w: %s", tool, err, out)
			}
		}
	}
	return nil
}
