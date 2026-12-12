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
	MethodServiceList   = "service.list"

	// StreamDial opens a dial stream: once the Server answers it, the
	// connection carries raw bytes to a port on the Sandbox's interface.
	StreamDial = "dial"

	// NotifySandboxProgress is sent by the Server while sandbox.create runs.
	NotifySandboxProgress = "sandbox.progress"
)

type Capability string

const (
	CapTemplates   Capability = "templates"
	CapFork        Capability = "fork"
	CapProfilePush Capability = "profile.push"
	CapServices    Capability = "services"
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
}

// Source is where a Sandbox came from; exactly one field is set.
type Source struct {
	Template string `json:"template,omitempty"`
	Image    string `json:"image,omitempty"`
	Fork     string `json:"fork,omitempty"`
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
	// Image is an outer image to start from instead of the Base Image.
	Image string `json:"image,omitempty"`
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

// SandboxRef names one of the caller's Sandboxes.
type SandboxRef struct {
	Name string `json:"name"`
}
