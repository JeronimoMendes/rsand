package docker

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/JeronimoMendes/rsand/protocol"
)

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
		if n := networks[resourceName(name)]; n != nil {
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
