package docker

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"net/netip"
	"os/exec"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/JeronimoMendes/rsand/internal/registrycache"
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

func protectHost(ctx context.Context, gateway netip.Addr) error {
	const chain = "RSAND-HOST"
	bridge := bridgePrefix + "+"
	for _, tool := range []string{"iptables", "ip6tables"} {
		// Update the policy atomically so restarting the Server leaves no gap.
		rules := []string{"*filter", ":" + chain + " - [0:0]", "-F " + chain}
		if tool == "iptables" {
			rules = append(rules, "-A "+chain+" -p tcp -m conntrack --ctorigdst "+gateway.String()+" --ctorigdstport "+registrycache.Port+" -j ACCEPT")
		}
		rules = append(rules, "-A "+chain+" -j REJECT")
		input := []string{"INPUT", "-i", bridge, "-m", "conntrack", "!", "--ctstate", "ESTABLISHED,RELATED", "-j"}
		for _, args := range [][]string{
			append(input, chain),
			{"DOCKER-USER", "-i", bridge, "-m", "conntrack", "--ctstate", "DNAT", "--ctdir", "ORIGINAL", "-j", chain},
		} {
			if !hasRule(ctx, tool, args) {
				rules = append(rules, "-I "+strings.Join(args, " "))
			}
		}
		for _, legacy := range [][]string{
			append(input, "REJECT"),
			{"INPUT", "-i", bridge, "-p", "tcp", "--dport", registrycache.Port, "-j", "ACCEPT"},
		} {
			if hasRule(ctx, tool, legacy) {
				rules = append(rules, "-D "+strings.Join(legacy, " "))
			}
		}
		rules = append(rules, "COMMIT", "")
		cmd := exec.CommandContext(ctx, tool+"-restore", "-w", "--noflush")
		cmd.Stdin = strings.NewReader(strings.Join(rules, "\n"))
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("protect Host with %s: %w: %s", tool, err, out)
		}
	}
	return nil
}

func hasRule(ctx context.Context, tool string, args []string) bool {
	return exec.CommandContext(ctx, tool, append([]string{"-w", "-C"}, args...)...).Run() == nil
}
