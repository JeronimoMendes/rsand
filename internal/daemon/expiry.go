package daemon

import (
	"context"
	"sync"
	"time"

	"github.com/JeronimoMendes/rsand/protocol"
)

// ttl turns a requested TTL into the one the Server grants: default_ttl when
// empty, clamped to max_ttl.
func (d *Daemon) ttl(requested string) (time.Duration, error) {
	if requested == "" {
		requested = d.cfg.Limits.DefaultTTL
	}
	ttl, err := time.ParseDuration(requested)
	if err != nil || ttl <= 0 {
		return 0, &protocol.Error{Code: protocol.CodeInvalidParams, Message: "a TTL is a positive duration like 8h or 30m"}
	}
	limit, err := time.ParseDuration(d.cfg.Limits.MaxTTL)
	if err != nil {
		return 0, err
	}
	return min(ttl, limit), nil
}

func (d *Daemon) expiresAt(requested string) (time.Time, error) {
	ttl, err := d.ttl(requested)
	if err != nil {
		return time.Time{}, err
	}
	return time.Now().UTC().Add(ttl).Truncate(time.Second), nil
}

func (d *Daemon) extend(ctx context.Context, owner string, p protocol.SandboxExtendParams) (protocol.Sandbox, error) {
	at, err := d.expiresAt(p.TTL)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	s, err := d.backend.ExtendSandbox(ctx, owner, p.Name, at)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	d.timers.schedule(s, d.expire)
	return s, nil
}

// Restore rebuilds the daemon's state from the Backend after a start:
// Sandboxes past Expiry are destroyed, the rest are started and their
// timers rescheduled. It returns once timers are set; starts run in the
// background.
func (d *Daemon) Restore(ctx context.Context) error {
	all, err := d.backend.AllSandboxes(ctx)
	if err != nil {
		return err
	}
	for _, s := range all {
		if s.ExpiresAt.After(time.Now()) {
			go func() {
				if err := d.backend.StartSandbox(context.WithoutCancel(ctx), s.Owner, s.Name); err != nil {
					d.log.Error("start sandbox", "owner", s.Owner, "sandbox", s.Name, "err", err)
				}
			}()
		}
		d.timers.schedule(s, d.expire)
	}
	return nil
}

// expire destroys a Sandbox whose timer fired, unless it was extended since.
// On failure it retries a minute later.
func (d *Daemon) expire(owner, name string) {
	ctx := context.Background()
	s, err := d.backend.GetSandbox(ctx, owner, name)
	if err == nil && s.ExpiresAt.After(time.Now()) {
		d.timers.schedule(s, d.expire)
		return
	}
	if err == nil {
		d.log.Info("expired", "owner", owner, "sandbox", name)
		err = d.backend.KillSandbox(ctx, owner, name)
	}
	if err != nil && protocol.CodeOf(err) != protocol.ErrNotFound {
		d.log.Error("expire sandbox", "owner", owner, "sandbox", name, "err", err)
		d.timers.schedule(protocol.Sandbox{Owner: owner, Name: name, ExpiresAt: time.Now().Add(time.Minute)}, d.expire)
	}
}

// timers holds one Expiry timer per Sandbox.
type timers struct {
	mu sync.Mutex
	m  map[[2]string]*time.Timer
}

func (t *timers) schedule(s protocol.Sandbox, fire func(owner, name string)) {
	key := [2]string{s.Owner, s.Name}
	t.mu.Lock()
	defer t.mu.Unlock()
	if old := t.m[key]; old != nil {
		old.Stop()
	}
	if t.m == nil {
		t.m = map[[2]string]*time.Timer{}
	}
	var timer *time.Timer
	timer = time.AfterFunc(time.Until(s.ExpiresAt), func() {
		t.mu.Lock()
		if t.m[key] == timer {
			delete(t.m, key)
		}
		t.mu.Unlock()
		fire(s.Owner, s.Name)
	})
	t.m[key] = timer
}

func (t *timers) cancel(owner, name string) {
	key := [2]string{owner, name}
	t.mu.Lock()
	defer t.mu.Unlock()
	if old := t.m[key]; old != nil {
		old.Stop()
		delete(t.m, key)
	}
}
