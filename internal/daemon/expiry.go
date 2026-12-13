package daemon

import (
	"context"
	"fmt"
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

// Restore reschedules every Sandbox's timers on daemon start; Expiry timers
// of Sandboxes that expired while the daemon was down fire at once.
func (d *Daemon) Restore(ctx context.Context) error {
	all, err := d.backend.AllSandboxes(ctx)
	if err != nil {
		return err
	}
	for _, s := range all {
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
		d.timers.replace(protocol.Sandbox{Owner: owner, Name: name, ExpiresAt: time.Now().Add(time.Minute)}, d.expire, nil)
	}
}

func (d *Daemon) notice(ctx context.Context, s protocol.Sandbox, offset time.Duration) {
	ctx, cancel := context.WithDeadline(ctx, s.ExpiresAt)
	defer cancel()
	lead := offset.String()
	switch {
	case offset == time.Minute:
		lead = "1 minute"
	case offset%time.Minute == 0:
		lead = fmt.Sprintf("%d minutes", offset/time.Minute)
	}
	message := fmt.Sprintf("rsand: this Sandbox expires in %s. Run `rsand extend` to keep it.", lead)
	if err := d.backend.NotifySessions(ctx, s, message); err != nil && ctx.Err() == nil && protocol.CodeOf(err) != protocol.ErrNotFound {
		d.log.Warn("expiry notice", "owner", s.Owner, "sandbox", s.Name, "err", err)
	}
}

// timers holds the Expiry and notice timers for each Sandbox.
type timers struct {
	mu      sync.Mutex
	m       map[[2]string]*sandboxTimers
	offsets [2]time.Duration
	notice  func(context.Context, protocol.Sandbox, time.Duration)
}

type sandboxTimers struct {
	expiry  *time.Timer
	notices []*time.Timer
	cancel  context.CancelFunc
}

func (s *sandboxTimers) stop() {
	s.cancel()
	s.expiry.Stop()
	for _, notice := range s.notices {
		notice.Stop()
	}
}

func (t *timers) schedule(s protocol.Sandbox, fire func(owner, name string)) {
	t.replace(s, fire, t.notice)
}

func (t *timers) replace(s protocol.Sandbox, fire func(owner, name string), notify func(context.Context, protocol.Sandbox, time.Duration)) {
	key := [2]string{s.Owner, s.Name}
	t.mu.Lock()
	defer t.mu.Unlock()
	if old := t.m[key]; old != nil {
		old.stop()
	}
	if t.m == nil {
		t.m = map[[2]string]*sandboxTimers{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	set := &sandboxTimers{cancel: cancel}
	t.m[key] = set
	set.expiry = time.AfterFunc(time.Until(s.ExpiresAt), func() {
		t.mu.Lock()
		active := t.m[key] == set
		if active {
			set.stop()
			delete(t.m, key)
		}
		t.mu.Unlock()
		if active {
			fire(s.Owner, s.Name)
		}
	})
	for _, offset := range t.offsets {
		if delay := time.Until(s.ExpiresAt.Add(-offset)); notify != nil && delay > 0 {
			set.notices = append(set.notices, time.AfterFunc(delay, func() {
				if ctx.Err() == nil {
					notify(ctx, s, offset)
				}
			}))
		}
	}
}

func (t *timers) cancel(owner, name string) {
	key := [2]string{owner, name}
	t.mu.Lock()
	defer t.mu.Unlock()
	if old := t.m[key]; old != nil {
		old.stop()
		delete(t.m, key)
	}
}
