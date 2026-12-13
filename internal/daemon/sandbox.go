package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"

	"github.com/distribution/reference"
	"github.com/docker/go-units"

	"github.com/JeronimoMendes/rsand/internal/jsonrpc"
	"github.com/JeronimoMendes/rsand/protocol"
)

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func decode(params json.RawMessage, v any) error {
	if len(params) == 0 {
		return nil
	}
	if err := json.Unmarshal(params, v); err != nil {
		return &protocol.Error{Code: protocol.CodeInvalidParams, Message: err.Error()}
	}
	return nil
}

func (d *Daemon) create(ctx context.Context, owner string, p protocol.SandboxCreateParams) (protocol.Sandbox, error) {
	if p.Name != "" && !validName.MatchString(p.Name) {
		return protocol.Sandbox{}, &protocol.Error{Code: protocol.CodeInvalidParams, Message: "a Sandbox name is lowercase letters, digits and dashes"}
	}
	expiresAt, err := d.expiresAt(p.TTL)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	resources, err := d.resources(p)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	var source protocol.Source
	switch {
	case p.Template != "" && p.Image != "":
		return protocol.Sandbox{}, &protocol.Error{Code: protocol.CodeInvalidParams, Message: "template and image are mutually exclusive"}
	case p.From != "":
		if !slices.Contains(d.cfg.Capabilities, protocol.CapFork) {
			return protocol.Sandbox{}, protocol.NewError(protocol.ErrUnsupported, "this Server doesn't support fork")
		}
		if !validName.MatchString(p.From) {
			return protocol.Sandbox{}, protocol.NewError(protocol.ErrNotFound, "no Sandbox named "+p.From)
		}
		source = protocol.Source{Fork: p.From}
	case p.Template != "":
		if _, err := d.templates(); err != nil {
			return protocol.Sandbox{}, err
		}
		if err := checkTemplateName(p.Template); err != nil {
			return protocol.Sandbox{}, err
		}
		source = protocol.Source{Template: p.Template}
	default:
		if err := d.checkImage(p.Image); err != nil {
			return protocol.Sandbox{}, err
		}
		source = protocol.Source{Image: p.Image}
	}
	release, err := d.reserve(ctx, owner)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	defer release()
	spec := SandboxSpec{
		Owner:     owner,
		Name:      p.Name,
		Source:    source,
		ExpiresAt: expiresAt,
		Resources: resources,
	}
	for attempt := 0; ; attempt++ {
		if p.Name == "" {
			spec.Name = randomName()
		}
		progress := func(status protocol.SandboxStatus, message string) {
			_ = jsonrpc.Notify(ctx, protocol.NotifySandboxProgress, protocol.SandboxProgress{Name: spec.Name, Status: status, Message: message})
		}
		s, err := d.backend.CreateSandbox(ctx, spec, progress)
		if p.Name == "" && attempt < 10 && protocol.CodeOf(err) == protocol.ErrNameTaken {
			continue
		}
		if err == nil || protocol.CodeOf(err) == protocol.ErrBootFailed {
			d.timers.schedule(s, d.expire)
		}
		switch {
		case err == nil:
			progress(protocol.StatusRunning, "")
		case protocol.CodeOf(err) == protocol.ErrBootFailed:
			progress(protocol.StatusBootFailed, err.Error())
		}
		return s, err
	}
}

func (d *Daemon) resources(p protocol.SandboxCreateParams) (protocol.Resources, error) {
	caps := d.cfg.Limits
	r := protocol.Resources{CPU: cmp.Or(p.CPU, caps.CPU), Memory: cmp.Or(p.Memory, caps.Memory)}
	if r.CPU < 1 {
		return r, &protocol.Error{Code: protocol.CodeInvalidParams, Message: "cpu must be at least 1"}
	}
	if r.CPU > caps.CPU {
		return r, protocol.NewError(protocol.ErrQuota, fmt.Sprintf("cpu %d is over this Server's cap of %d", r.CPU, caps.CPU))
	}
	memory, err := units.RAMInBytes(r.Memory)
	if err != nil || memory <= 0 {
		return r, &protocol.Error{Code: protocol.CodeInvalidParams, Message: fmt.Sprintf("memory %q is not a size like 512m or 4g", r.Memory)}
	}
	if maxMemory, err := units.RAMInBytes(caps.Memory); err != nil || memory > maxMemory {
		return r, protocol.NewError(protocol.ErrQuota, fmt.Sprintf("memory %s is over this Server's cap of %s", r.Memory, caps.Memory))
	}
	return r, nil
}

// checkImage allows the Base Image (no image) and images from an allowed
// registry.
func (d *Daemon) checkImage(image string) error {
	if image == "" {
		return nil
	}
	ref, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return &protocol.Error{Code: protocol.CodeInvalidParams, Message: fmt.Sprintf("%q is not an image reference", image)}
	}
	if d.cfg.AllowedRegistries != nil && !slices.Contains(d.cfg.AllowedRegistries, reference.Domain(ref)) {
		return protocol.NewError(protocol.ErrUnsupported, fmt.Sprintf("this Server doesn't allow images from %s", reference.Domain(ref)))
	}
	return nil
}

// reserve counts a Sandbox being created against the owner's max_sandboxes
// until release is called.
func (d *Daemon) reserve(ctx context.Context, owner string) (release func(), err error) {
	release = func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.creating[owner]--
	}
	if d.cfg.Limits.MaxSandboxes == nil {
		return func() {}, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	existing, err := d.backend.ListSandboxes(ctx, owner)
	if err != nil {
		return nil, err
	}
	if limit := *d.cfg.Limits.MaxSandboxes; len(existing)+d.creating[owner] >= limit {
		return nil, protocol.NewError(protocol.ErrQuota, fmt.Sprintf("you already have %d Sandboxes, this Server's limit", limit))
	}
	d.creating[owner]++
	return release, nil
}

var (
	adjectives = []string{"brave", "calm", "clever", "eager", "fancy", "gentle", "happy", "jolly", "kind", "lively", "lucky", "merry", "nimble", "proud", "quick", "quiet", "shiny", "silly", "swift", "witty"}
	animals    = []string{"otter", "badger", "beaver", "crane", "falcon", "ferret", "gecko", "heron", "koala", "lemur", "lynx", "marten", "newt", "panda", "puffin", "quokka", "raven", "seal", "tapir", "walrus"}
)

func randomName() string {
	return adjectives[rand.IntN(len(adjectives))] + "-" + animals[rand.IntN(len(animals))]
}
