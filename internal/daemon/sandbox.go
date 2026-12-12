package daemon

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"regexp"
	"time"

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
	ttl, err := time.ParseDuration(d.cfg.Limits.DefaultTTL)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	spec := SandboxSpec{
		Owner:     owner,
		Name:      p.Name,
		ExpiresAt: time.Now().UTC().Add(ttl).Truncate(time.Second),
		Resources: protocol.Resources{CPU: d.cfg.Limits.CPU, Memory: d.cfg.Limits.Memory},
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
		switch {
		case err == nil:
			progress(protocol.StatusRunning, "")
		case protocol.CodeOf(err) == protocol.ErrBootFailed:
			progress(protocol.StatusBootFailed, err.Error())
		}
		return s, err
	}
}

var (
	adjectives = []string{"brave", "calm", "clever", "eager", "fancy", "gentle", "happy", "jolly", "kind", "lively", "lucky", "merry", "nimble", "proud", "quick", "quiet", "shiny", "silly", "swift", "witty"}
	animals    = []string{"otter", "badger", "beaver", "crane", "falcon", "ferret", "gecko", "heron", "koala", "lemur", "lynx", "marten", "newt", "panda", "puffin", "quokka", "raven", "seal", "tapir", "walrus"}
)

func randomName() string {
	return adjectives[rand.IntN(len(adjectives))] + "-" + animals[rand.IntN(len(animals))]
}
