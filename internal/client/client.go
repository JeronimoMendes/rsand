// Package client speaks the rsand protocol to a Server over a Transport.
package client

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	"github.com/JeronimoMendes/rsand/internal/jsonrpc"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

type Client struct {
	rpc       *jsonrpc.Client
	transport transport.Transport
	Hello     protocol.Hello

	mu       sync.Mutex
	progress func(protocol.SandboxProgress)
}

// Connect opens a control stream and performs the hello handshake.
func Connect(ctx context.Context, t transport.Transport) (*Client, error) {
	rwc, err := t.Control(ctx)
	if err != nil {
		return nil, err
	}
	c := &Client{transport: t}
	c.rpc = jsonrpc.NewClient(rwc, c.notify)
	if err := c.rpc.Call(ctx, protocol.MethodHello, nil, &c.Hello); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) Close() error { return c.rpc.Close() }

func (c *Client) notify(method string, params json.RawMessage) {
	if method != protocol.NotifySandboxProgress {
		return
	}
	c.mu.Lock()
	progress := c.progress
	c.mu.Unlock()
	var p protocol.SandboxProgress
	if progress != nil && json.Unmarshal(params, &p) == nil {
		progress(p)
	}
}

// Require fails unless the Server advertises capability.
func (c *Client) Require(capability protocol.Capability) error {
	if slices.Contains(c.Hello.Capabilities, capability) {
		return nil
	}
	return fmt.Errorf("this Server doesn't support %s", capability)
}

// CreateSandbox creates a Sandbox and returns once it is running, passing
// each progress notification to progress (which may be nil).
func (c *Client) CreateSandbox(ctx context.Context, params protocol.SandboxCreateParams, progress func(protocol.SandboxProgress)) (protocol.Sandbox, error) {
	if params.From != "" {
		if err := c.Require(protocol.CapFork); err != nil {
			return protocol.Sandbox{}, err
		}
	} else if params.Template != "" {
		if err := c.Require(protocol.CapTemplates); err != nil {
			return protocol.Sandbox{}, err
		}
	}
	c.mu.Lock()
	c.progress = progress
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.progress = nil
		c.mu.Unlock()
	}()
	var s protocol.Sandbox
	err := c.rpc.Call(ctx, protocol.MethodSandboxCreate, params, &s)
	return s, err
}

func (c *Client) ListSandboxes(ctx context.Context) ([]protocol.Sandbox, error) {
	var res protocol.SandboxListResult
	if err := c.rpc.Call(ctx, protocol.MethodSandboxList, nil, &res); err != nil {
		return nil, err
	}
	return res.Sandboxes, nil
}

func (c *Client) GetSandbox(ctx context.Context, name string) (protocol.Sandbox, error) {
	var s protocol.Sandbox
	err := c.rpc.Call(ctx, protocol.MethodSandboxGet, protocol.SandboxRef{Name: name}, &s)
	return s, err
}

func (c *Client) ExtendSandbox(ctx context.Context, params protocol.SandboxExtendParams) (protocol.Sandbox, error) {
	var s protocol.Sandbox
	err := c.rpc.Call(ctx, protocol.MethodSandboxExtend, params, &s)
	return s, err
}

func (c *Client) KillSandbox(ctx context.Context, name string) error {
	return c.rpc.Call(ctx, protocol.MethodSandboxKill, protocol.SandboxRef{Name: name}, nil)
}

func (c *Client) SaveSandbox(ctx context.Context, name, template string, replace bool) (protocol.Template, error) {
	var t protocol.Template
	if err := c.Require(protocol.CapTemplates); err != nil {
		return t, err
	}
	err := c.rpc.Call(ctx, protocol.MethodSandboxSave, protocol.SandboxSaveParams{Name: name, Template: template, Replace: replace}, &t)
	return t, err
}

func (c *Client) ListTemplates(ctx context.Context) ([]protocol.Template, error) {
	if err := c.Require(protocol.CapTemplates); err != nil {
		return nil, err
	}
	var res protocol.TemplateListResult
	if err := c.rpc.Call(ctx, protocol.MethodTemplateList, nil, &res); err != nil {
		return nil, err
	}
	return res.Templates, nil
}

func (c *Client) DeleteTemplate(ctx context.Context, name string) error {
	if err := c.Require(protocol.CapTemplates); err != nil {
		return err
	}
	return c.rpc.Call(ctx, protocol.MethodTemplateDelete, protocol.TemplateRef{Name: name}, nil)
}

func (c *Client) ListSessions(ctx context.Context, sandbox string) ([]protocol.Session, error) {
	var res protocol.SessionListResult
	if err := c.rpc.Call(ctx, protocol.MethodSessionList, protocol.SandboxRef{Name: sandbox}, &res); err != nil {
		return nil, err
	}
	return res.Sessions, nil
}

func (c *Client) ListServices(ctx context.Context, sandbox string) ([]protocol.Service, error) {
	if err := c.Require(protocol.CapServices); err != nil {
		return nil, err
	}
	var res protocol.ServiceListResult
	if err := c.rpc.Call(ctx, protocol.MethodServiceList, protocol.SandboxRef{Name: sandbox}, &res); err != nil {
		return nil, err
	}
	return res.Services, nil
}
