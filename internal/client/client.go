// Package client speaks the rsand protocol to a Server over a Transport.
package client

import (
	"context"
	"fmt"
	"slices"

	"github.com/JeronimoMendes/rsand/internal/jsonrpc"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

type Client struct {
	rpc   *jsonrpc.Client
	Hello protocol.Hello
}

// Connect opens a control stream and performs the hello handshake.
func Connect(ctx context.Context, t transport.Transport) (*Client, error) {
	rwc, err := t.Control(ctx)
	if err != nil {
		return nil, err
	}
	c := &Client{rpc: jsonrpc.NewClient(rwc)}
	if err := c.rpc.Call(ctx, protocol.MethodHello, nil, &c.Hello); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) Close() error { return c.rpc.Close() }

// Require fails unless the Server advertises capability.
func (c *Client) Require(capability protocol.Capability) error {
	if slices.Contains(c.Hello.Capabilities, capability) {
		return nil
	}
	return fmt.Errorf("this Server doesn't support %s", capability)
}

func (c *Client) ListSandboxes(ctx context.Context) ([]protocol.Sandbox, error) {
	var res protocol.SandboxListResult
	if err := c.rpc.Call(ctx, protocol.MethodSandboxList, nil, &res); err != nil {
		return nil, err
	}
	return res.Sandboxes, nil
}
