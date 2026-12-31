package guard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// The kinds of trying the watch tells apart.
const (
	// SuspectKeys is many different keys nobody was given.
	SuspectKeys = "keys"
	// SuspectDoors is one known caller refused, or finding nothing, far and wide.
	SuspectDoors = "doors"
)

type limit struct {
	name  string
	kind  string
	tries int
}

// How many different things one caller tries in window before it is told of.
// One broken client that sends the same dead key all day is one thing.
var (
	keysFromOne  = limit{"one", SuspectKeys, 10}
	keysFromAll  = limit{"all", SuspectKeys, 100}
	doorsFromOne = limit{"doors", SuspectDoors, 100}
)

const (
	window = 10 * time.Minute
	// callersMax bounds the memory a flood of addresses can take.
	callersMax = 20_000
	everywhere = "*"
)

type tally struct {
	ends   time.Time
	things map[string]struct{}
	told   bool
}

// watch notes what a port refuses and tells of somebody who keeps trying. It
// blocks nobody: many people can share an address. Each process watches what
// it answered itself.
type watch struct {
	mu        sync.Mutex
	seen      map[string]*tally
	suspected metric.Int64Counter
	log       *slog.Logger
	now       func() time.Time
}

func newWatch(suspected metric.Int64Counter, log *slog.Logger, now func() time.Time) *watch {
	for _, k := range []string{SuspectKeys, SuspectDoors} {
		suspected.Add(context.Background(), 0, metric.WithAttributes(attribute.String("kind", k)))
	}
	return &watch{seen: map[string]*tally{}, suspected: suspected, log: log, now: now}
}

func (w *watch) unknownKey(ctx context.Context, key, address string) {
	thing := digest(key)
	// A signed token or assertion is new each time it is made, and none can
	// be guessed, so all of them from one place are one thing.
	if strings.Count(key, ".") == 2 {
		thing = "signed"
	}
	if w.reaches(keysFromOne, address, thing) {
		w.tell(ctx, keysFromOne, "address", address)
	}
	if w.reaches(keysFromAll, everywhere, thing) {
		w.tell(ctx, keysFromAll, "address", everywhere)
	}
}

func (w *watch) denied(ctx context.Context, who, address, what string) {
	// The caller is named by a digest: the same one in every line, and never
	// their address or their key.
	caller := digest(who)
	if w.reaches(doorsFromOne, caller, digest(what)) {
		w.tell(ctx, doorsFromOne, "caller", caller, "address", address)
	}
}

// reaches notes one thing a caller tried: true the moment the different ones
// first reach the limit in its window.
func (w *watch) reaches(l limit, who, thing string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	now, key := w.now(), l.name+"\n"+who
	t := w.seen[key]
	if t == nil || !now.Before(t.ends) {
		if t == nil && len(w.seen) >= callersMax {
			for k, v := range w.seen {
				if !now.Before(v.ends) {
					delete(w.seen, k)
				}
			}
			if len(w.seen) >= callersMax {
				return false
			}
		}
		t = &tally{ends: now.Add(window), things: map[string]struct{}{}}
		w.seen[key] = t
	}
	if t.told {
		return false
	}
	t.things[thing] = struct{}{}
	if len(t.things) < l.tries {
		return false
	}
	t.told, t.things = true, nil
	return true
}

func (w *watch) tell(ctx context.Context, l limit, detail ...any) {
	w.suspected.Add(ctx, 1, metric.WithAttributes(attribute.String("kind", l.kind)))
	w.log.WarnContext(ctx, "abuse suspected", append([]any{"kind", l.kind, "tries", l.tries}, detail...)...)
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func contextOf(r *http.Request) context.Context {
	if r == nil {
		return context.Background()
	}
	return r.Context()
}
