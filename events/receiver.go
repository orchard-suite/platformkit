package events

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Delivery is one message a broker handed over. The receiver settles each
// one exactly once: Complete when it is done with it, Abandon to have the
// broker hand it over again, or Reject to set aside a message that can
// never be read.
type Delivery interface {
	Body() []byte
	Complete(ctx context.Context) error
	Abandon(ctx context.Context) error
	Reject(ctx context.Context, reason string) error
}

// Source is a broker subscription. Receive waits until it has at least one
// message or ctx ends.
type Source interface {
	Receive(ctx context.Context) ([]Delivery, error)
	Close(ctx context.Context) error
}

// Store remembers the events a receiver handled, so each is acted on once.
// Keep runs only after the work is done: a receiver that stops in between
// acts again on the next delivery, which a Reread handler makes harmless.
type Store interface {
	Seen(ctx context.Context, k Key) (bool, error)
	Keep(ctx context.Context, k Key, at time.Time) error
	// Forget drops the keys kept before a time.
	Forget(ctx context.Context, before time.Time) error
}

// Handler does the work one event starts.
type Handler interface {
	Handle(ctx context.Context, e Event) error
}

// Reread is the only kind of Handler: Read reads the thing the event names
// again from its source, and Act works from what it read, never from the
// event's text alone (Orchard decision 1008). Act still gets the event, as
// the cause the work names.
func Reread[T any](read func(ctx context.Context, e Event) (T, error), act func(ctx context.Context, e Event, now T) error) Handler {
	return reread[T]{read: read, act: act}
}

type reread[T any] struct {
	read func(context.Context, Event) (T, error)
	act  func(context.Context, Event, T) error
}

func (r reread[T]) Handle(ctx context.Context, e Event) error {
	now, err := r.read(ctx, e)
	if err != nil {
		return fmt.Errorf("read %s again: %w", e.Subject, err)
	}
	return r.act(ctx, e, now)
}

// Config sets up a receiver.
type Config struct {
	// Service names the member, for its metric, <service>.events.received.
	Service string
	Source  Source
	Store   Store
	Log     *slog.Logger
	// KeepFor is how long a handled event's key is kept. A broker hands an
	// event over again within minutes, so the default is 7 days.
	KeepFor time.Duration
	// Now is the clock; tests set it.
	Now func() time.Time
}

// Receiver takes events from a source and hands each, once, to the
// handler for its type.
type Receiver struct {
	cfg      Config
	routes   []route
	received metric.Int64Counter
}

type route struct {
	pattern string
	h       Handler
}

// The outcomes the receiver counts, one per delivery.
const (
	OutcomeActed     = "acted"
	OutcomeDuplicate = "duplicate"
	OutcomeIgnored   = "ignored"
	OutcomeRejected  = "rejected"
	OutcomeFailed    = "failed"
)

// NewReceiver registers the receiver's counter on the global meter
// provider, so call it after telemetry.Setup.
func NewReceiver(cfg Config) (*Receiver, error) {
	if cfg.Service == "" || cfg.Source == nil || cfg.Store == nil {
		return nil, errors.New("events: a receiver needs a service name, a source, and a store")
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.KeepFor <= 0 {
		cfg.KeepFor = 7 * 24 * time.Hour
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	received, err := otel.Meter(cfg.Service).Int64Counter(cfg.Service+".events.received",
		metric.WithDescription("Events taken from the broker, by type and outcome: acted, duplicate, ignored (no handler), rejected (not an event), or failed (handed back)."))
	if err != nil {
		return nil, err
	}
	return &Receiver{cfg: cfg, received: received}, nil
}

// Handle routes events of a type to h. A pattern is a type, or a prefix
// ending in "*": "Microsoft.KeyVault.*". The first route that matches wins.
func (r *Receiver) Handle(pattern string, h Handler) {
	r.routes = append(r.routes, route{pattern: pattern, h: h})
}

func (r *Receiver) handler(typ string) Handler {
	for _, rt := range r.routes {
		if p, ok := strings.CutSuffix(rt.pattern, "*"); ok && strings.HasPrefix(typ, p) || rt.pattern == typ {
			return rt.h
		}
	}
	return nil
}

// Run receives until ctx ends, then closes the source. It forgets old keys
// once an hour.
func (r *Receiver) Run(ctx context.Context) error {
	defer r.cfg.Source.Close(context.WithoutCancel(ctx))
	forgot := time.Time{}
	for {
		if now := r.cfg.Now(); now.Sub(forgot) >= time.Hour {
			if err := r.cfg.Store.Forget(ctx, now.Add(-r.cfg.KeepFor)); err != nil {
				r.cfg.Log.WarnContext(ctx, "events: could not forget old keys", "error", err)
			}
			forgot = now
		}
		batch, err := r.cfg.Source.Receive(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			r.cfg.Log.WarnContext(ctx, "events: receive failed", "error", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(5 * time.Second):
			}
			continue
		}
		for _, d := range batch {
			r.Deliver(ctx, d)
		}
	}
}

// Deliver handles one delivery and settles it, and answers its outcome.
func (r *Receiver) Deliver(ctx context.Context, d Delivery) string {
	e, err := Parse(d.Body())
	if err != nil {
		r.cfg.Log.WarnContext(ctx, "events: rejected a message that is not an event", "error", err)
		r.settle(ctx, "", d.Reject(ctx, err.Error()))
		return r.count(ctx, "", OutcomeRejected)
	}
	log := r.cfg.Log.With("type", e.Type, "source", e.Source, "id", e.ID, "subject", e.Subject)
	h := r.handler(e.Type)
	if h == nil {
		log.DebugContext(ctx, "events: no handler for this type")
		r.settle(ctx, e.Type, d.Complete(ctx))
		return r.count(ctx, e.Type, OutcomeIgnored)
	}
	seen, err := r.cfg.Store.Seen(ctx, e.Key())
	if err != nil {
		log.WarnContext(ctx, "events: could not read the store; handed back", "error", err)
		r.settle(ctx, e.Type, d.Abandon(ctx))
		return r.count(ctx, e.Type, OutcomeFailed)
	}
	if seen {
		log.DebugContext(ctx, "events: already handled")
		r.settle(ctx, e.Type, d.Complete(ctx))
		return r.count(ctx, e.Type, OutcomeDuplicate)
	}
	if err := h.Handle(ctx, e); err != nil {
		log.WarnContext(ctx, "events: the handler failed; handed back", "error", err)
		r.settle(ctx, e.Type, d.Abandon(ctx))
		return r.count(ctx, e.Type, OutcomeFailed)
	}
	if err := r.cfg.Store.Keep(ctx, e.Key(), r.cfg.Now()); err != nil {
		log.WarnContext(ctx, "events: acted, but could not keep the key", "error", err)
	}
	log.InfoContext(ctx, "events: acted")
	r.settle(ctx, e.Type, d.Complete(ctx))
	return r.count(ctx, e.Type, OutcomeActed)
}

func (r *Receiver) settle(ctx context.Context, typ string, err error) {
	if err != nil {
		r.cfg.Log.WarnContext(ctx, "events: could not settle a delivery; the broker hands it over again", "type", typ, "error", err)
	}
}

func (r *Receiver) count(ctx context.Context, typ, outcome string) string {
	r.received.Add(ctx, 1, metric.WithAttributes(attribute.String("type", typ), attribute.String("outcome", outcome)))
	return outcome
}
