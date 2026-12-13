package registrycache

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os/exec"
	"strings"
)

const (
	Host      = "rsand-registry"
	Port      = "15000"
	Mirror    = "http://" + Host + ":" + Port
	Container = "rsand.registry-cache"
	ProxyPort = "5000"
	Registry  = "127.0.0.1:5001"
)

func Gateway(ctx context.Context) (netip.Addr, error) {
	out, err := exec.CommandContext(ctx, "docker", "network", "inspect", "--format", `{{range .IPAM.Config}}{{println .Gateway}}{{end}}`, "bridge").Output()
	if err != nil {
		return netip.Addr{}, fmt.Errorf("inspect Docker's default bridge: %w", err)
	}
	for _, s := range strings.Fields(string(out)) {
		if addr, err := netip.ParseAddr(s); err == nil && addr.Is4() {
			return addr, nil
		}
	}
	return netip.Addr{}, errors.New("no IPv4 gateway on Docker's default bridge")
}
