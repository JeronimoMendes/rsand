// Package protocol holds the rsand protocol types shared by the client and the Server.
package protocol

import (
	"encoding/json"
	"time"
)

const Version = "1.0"

const (
	MethodHello         = "hello"
	MethodSandboxCreate = "sandbox.create"
	MethodSandboxList   = "sandbox.list"
	MethodSandboxGet    = "sandbox.get"
	MethodSandboxKill   = "sandbox.kill"
	MethodSandboxExtend = "sandbox.extend"
	MethodSessionList   = "session.list"
	MethodServiceList   = "service.list"

	MethodSandboxSave    = "sandbox.save"
	MethodTemplateList   = "template.list"
	MethodTemplateDelete = "template.delete"

	// StreamDial opens a dial stream: once the Server answers it, the
	// connection carries raw bytes to a port on the Sandbox's interface.
	StreamDial = "dial"

	// StreamExec runs one foreground command without a terminal or Session.
	StreamExec = "exec"

	// StreamProfilePush carries a tar archive after the request line. The
	// Server responds once it has applied the archive or rejected the push.
	StreamProfilePush = "profile.push"

	// NotifySandboxProgress is sent by the Server while sandbox.create runs.
	NotifySandboxProgress = "sandbox.progress"
)

type Capability string

const (
	CapTemplates   Capability = "templates"
	CapFork        Capability = "fork"
	CapProfilePush Capability = "profile.push"
	CapServices    Capability = "services"
	CapExec        Capability = "exec"
)

type Hello struct {
	Protocol     string       `json:"protocol"`
	Server       string       `json:"server"`
	Capabilities []Capability `json:"capabilities"`
	Limits       Limits       `json:"limits"`
}

type Limits struct {
	DefaultTTL   string `json:"default_ttl"`
	MaxTTL       string `json:"max_ttl"`
	MaxSandboxes *int   `json:"max_sandboxes"`
	CPU          int    `json:"cpu"`
	Memory       string `json:"memory"`
}

type SandboxStatus string

const (
	StatusCreating   SandboxStatus = "creating"
	StatusBooting    SandboxStatus = "booting"
	StatusRunning    SandboxStatus = "running"
	StatusBootFailed SandboxStatus = "boot_failed"
	StatusPaused     SandboxStatus = "paused"
	StatusDestroying SandboxStatus = "destroying"
)

type Sandbox struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Owner     string        `json:"owner"`
	Status    SandboxStatus `json:"status"`
	Source    Source        `json:"source"`
	CreatedAt time.Time     `json:"created_at"`
	ExpiresAt time.Time     `json:"expires_at"`
	Resources Resources     `json:"resources"`
	Sessions  []Session     `json:"sessions"`
	Size      int64         `json:"size,omitempty"`
}

type Resources struct {
	CPU    int    `json:"cpu"`
	Memory string `json:"memory"`
}

type Session struct {
	Name      string    `json:"name"`
	Command   string    `json:"command"`
	CreatedAt time.Time `json:"created_at"`
	Attached  int       `json:"attached"`
}

type Template struct {
	Name      string    `json:"name"`
	Owner     string    `json:"owner"`
	Source    Source    `json:"source"`
	CreatedAt time.Time `json:"created_at"`
	Size      int64     `json:"size"`
}

type SandboxListResult struct {
	Sandboxes []Sandbox `json:"sandboxes"`
}

type SandboxCreateParams struct {
	Name string `json:"name,omitempty"`
	// TTL is a Go duration ("8h"). The Server clamps it to max_ttl and uses
	// default_ttl when it is empty.
	TTL string `json:"ttl,omitempty"`
	// Image is an outer image to start from instead of the Base Image.
	Image string `json:"image,omitempty"`
	// Template is a Template to start from; exclusive with Image.
	Template string `json:"template,omitempty"`
	// From names one of the caller's Sandboxes and takes precedence over Image and Template.
	From string `json:"from,omitempty"`
	// CPU and Memory default to the Server's caps.
	CPU    int    `json:"cpu,omitempty"`
	Memory string `json:"memory,omitempty"`
	// RegistryAuth is reserved for later; v1 Servers ignore it.
	RegistryAuth json.RawMessage `json:"registry_auth,omitempty"`
}

type SandboxProgress struct {
	Name    string        `json:"name"`
	Status  SandboxStatus `json:"status"`
	Message string        `json:"message,omitempty"`
}

// SandboxExtendParams sets a Sandbox's Expiry to now + TTL, with TTL treated
// as in SandboxCreateParams.
type SandboxExtendParams struct {
	Name string `json:"name"`
	TTL  string `json:"ttl,omitempty"`
}

// ExecParams identifies the Sandbox and the literal argv to run in it.
type ExecParams struct {
	Sandbox string   `json:"sandbox"`
	Command []string `json:"command"`
}

type ExecResult struct {
	ExitCode int `json:"exit_code"`
}

// DialParams names a port, or a service to resolve to its lowest published
// TCP port.
type DialParams struct {
	Sandbox string `json:"sandbox"`
	Port    int    `json:"port,omitempty"`
	Service string `json:"service,omitempty"`
}

// Service names a service and its published TCP ports in ascending order.
type Service struct {
	Name  string `json:"name"`
	Ports []int  `json:"ports"`
}

type ServiceListResult struct {
	Services []Service `json:"services"`
}

type SandboxRef struct {
	Name string `json:"name"`
}

type SandboxSaveParams struct {
	// Name is the Sandbox to save.
	Name     string `json:"name"`
	Template string `json:"template"`
	// Replace allows replacing the caller's own Template of that name.
	Replace bool `json:"replace,omitempty"`
}

type TemplateListResult struct {
	Templates []Template `json:"templates"`
}

type TemplateRef struct {
	Name string `json:"name"`
}

type SessionListResult struct {
	Sessions []Session `json:"sessions"`
}
