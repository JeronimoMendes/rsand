package docker

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os/exec"

	cerrdefs "github.com/containerd/errdefs"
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

func (b *Backend) removeNetwork(ctx context.Context, id string) error {
	_, err := b.docker.NetworkRemove(ctx, id, client.NetworkRemoveOptions{})
	if cerrdefs.IsNotFound(err) {
		return nil
	}
	return err
}

func protectHost(ctx context.Context) error {
	// Docker filters forwarded traffic, not traffic destined for the Host.
	// Keep replies to Host-initiated connections (including dial) working.
	args := []string{"INPUT", "-i", bridgePrefix + "+", "-m", "conntrack", "!", "--ctstate", "ESTABLISHED,RELATED", "-j", "REJECT"}
	for _, tool := range []string{"iptables", "ip6tables"} {
		if exec.CommandContext(ctx, tool, append([]string{"-w", "-C"}, args...)...).Run() == nil {
			continue
		}
		if out, err := exec.CommandContext(ctx, tool, append([]string{"-w", "-I"}, args...)...).CombinedOutput(); err != nil {
			return fmt.Errorf("protect Host with %s: %w: %s", tool, err, out)
		}
	}
	return nil
}
