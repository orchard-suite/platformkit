// Package guard stands in front of a member's port and shuts it by default.
// Every route is refused to whoever does not say who they are, before the
// route runs, unless the port names it as a public door and why. It counts
// who was let in and who was refused, watches for somebody who keeps trying,
// and tells a browser who may frame the pages.
//
// The guard asks for an identity or a key; the route's own gate still judges
// it. guardtest walks every route of a port and fails when one answers a
// caller it should refuse.
package guard

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/felixge/httpsnoop"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/orchard-suite/platformkit/v3/door"
)

// Kind is who a port is for.
type Kind string

const (
	// People come through the front door, which names them on every request.
	People Kind = "people"
	// Machines carry a key, which the route judges.
	Machines Kind = "machines"
)

// Door is one route open to somebody who has not said who they are.
type Door struct {
	// Pattern is the route's own, exactly as the mux has it.
	Pattern string
	// Why somebody nobody knows may open it.
	Why string
	// Keyed marks a route that checks something the request carries in a
	// place of its own, such as a webhook's signature. It must refuse a
	// request that carries nothing.
	Keyed bool
}

// Mux is an http.ServeMux that remembers its patterns, so a port can hold
// its public doors to routes that exist and a test can walk them all.
type Mux struct {
	http.ServeMux
	patterns []string
}

// NewMux makes an empty Mux.
func NewMux() *Mux { return &Mux{} }

// Handle registers h for pattern.
func (m *Mux) Handle(pattern string, h http.Handler) {
	m.ServeMux.Handle(pattern, h)
	m.patterns = append(m.patterns, pattern)
}

// HandleFunc registers h for pattern.
func (m *Mux) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	m.Handle(pattern, http.HandlerFunc(h))
}

// Patterns lists every pattern, in the order they were registered.
func (m *Mux) Patterns() []string { return slices.Clone(m.patterns) }

// Config is one port.
type Config struct {
	// Service names the metrics, such as `annals`.
	Service string
	Kind    Kind
	// Public is the whole list of routes open to anybody.
	Public []Door
	// Key reads the key a machine sent. Nil reads Authorization.
	Key func(*http.Request) string
	// Person reads who the proxy in front says the person is, and empty when
	// it named nobody. Nil reads the front door's header. Set it for a member
	// that runs behind another proxy, whose headers are settings.
	Person func(*http.Request) string
	// AddressHeader is the header the proxy in front writes the caller's
	// address to, such as Cf-Connecting-Ip. Name one only where the proxy
	// replaces what a caller sent. Empty takes the connection's own.
	AddressHeader string
	// FramedBy lists the origins, beside the port's own, whose pages may
	// frame these.
	FramedBy []string
	// Refuse writes a refusal in the member's own error shape. Nil writes
	// the message as plain text.
	Refuse door.Refusal
}

// Port is a guarded mux.
type Port struct {
	cfg    Config
	mux    *Mux
	log    *slog.Logger
	public map[string]Door
	frames string
	cross  *http.CrossOriginProtection
	auth   metric.Int64Counter
	watch  *watch
}

// New guards mux. It refuses a public door that names no route, or gives no
// reason, so the list never outlives what it lists.
func New(mux *Mux, cfg Config, log *slog.Logger) (*Port, error) {
	if cfg.Service == "" {
		return nil, errors.New("guard: a port needs its service's name")
	}
	if cfg.Kind != People && cfg.Kind != Machines {
		return nil, fmt.Errorf("guard: a port is for %q or %q, not %q", People, Machines, cfg.Kind)
	}
	public := map[string]Door{}
	for _, d := range cfg.Public {
		if d.Why == "" {
			return nil, fmt.Errorf("guard: public door %q gives no reason", d.Pattern)
		}
		if !slices.Contains(mux.patterns, d.Pattern) {
			return nil, fmt.Errorf("guard: public door %q is no route of this port", d.Pattern)
		}
		public[d.Pattern] = d
	}
	if cfg.Person == nil {
		cfg.Person = func(r *http.Request) string {
			who, _ := door.Read(r)
			return who.Email
		}
	}
	if cfg.Key == nil {
		cfg.Key = func(r *http.Request) string { return r.Header.Get("Authorization") }
	}
	m := otel.Meter(cfg.Service)
	auth, err := m.Int64Counter(cfg.Service+".auth", metric.WithDescription("Requests by whether the caller was let in: ok, refused (nobody known), denied (known, and not allowed)."))
	if err != nil {
		return nil, err
	}
	suspected, err := m.Int64Counter(cfg.Service+".abuse.suspected", metric.WithDescription("Times somebody seemed to be trying to get in, by kind."))
	if err != nil {
		return nil, err
	}
	p := &Port{cfg: cfg, mux: mux, log: log, public: public, auth: auth, watch: newWatch(suspected, log, time.Now),
		frames: strings.Join(append([]string{"frame-ancestors 'self'"}, cfg.FramedBy...), " "), cross: http.NewCrossOriginProtection()}
	// An alert on a rise needs the series to stand at zero before the first one.
	for _, o := range []string{"ok", "refused", "denied"} {
		p.count(nil, o, 0)
	}
	return p, nil
}

// Mux is the mux behind the guard.
func (p *Port) Mux() *Mux { return p.mux }

// Kind is who the port is for.
func (p *Port) Kind() Kind { return p.cfg.Kind }

// Public is the port's list of doors open to anybody.
func (p *Port) Public() []Door { return slices.Clone(p.cfg.Public) }

func (p *Port) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The mux sets the same pattern again when it serves; a refusal here
	// never reaches it, and its span and metric still name the route.
	_, r.Pattern = p.mux.Handler(r)
	status := http.StatusOK
	wrote := false
	w = httpsnoop.Wrap(w, httpsnoop.Hooks{
		WriteHeader: func(next httpsnoop.WriteHeaderFunc) httpsnoop.WriteHeaderFunc {
			return func(code int) {
				if !wrote && code >= http.StatusOK {
					wrote, status = true, code
					p.headers(w.Header())
				}
				next(code)
			}
		},
		Write: func(next httpsnoop.WriteFunc) httpsnoop.WriteFunc {
			return func(b []byte) (int, error) {
				if !wrote {
					wrote = true
					p.headers(w.Header())
				}
				return next(b)
			}
		},
	})

	d, public := p.public[r.Pattern]
	who, known := p.caller(r)
	if !public && !known {
		p.log.WarnContext(r.Context(), "refused: nobody known", "door", p.cfg.Kind, "route", r.Pattern, "address", p.address(r))
		p.count(r, "refused", 1)
		p.refuse(w, r, http.StatusUnauthorized, p.signIn())
		return
	}
	if p.cfg.Kind == People {
		if err := p.cross.Check(r); err != nil {
			p.log.WarnContext(r.Context(), "refused: a change sent from another site", "route", r.Pattern, "origin", r.Header.Get("Origin"), "address", p.address(r))
			p.count(r, "denied", 1)
			p.refuse(w, r, http.StatusForbidden, "This change came from another site. Open the page here and make it there.")
			return
		}
	}
	tried := &triedKey{}
	p.mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), triedKey{}, tried)))

	switch {
	case tried.key != "":
		p.count(r, "refused", 1)
		p.watch.unknownKey(r.Context(), tried.key, p.address(r))
	case status == http.StatusUnauthorized:
		p.count(r, "refused", 1)
		if known {
			p.watch.unknownKey(r.Context(), who, p.address(r))
		}
	case public && !d.Keyed:
	case status == http.StatusForbidden:
		p.count(r, "denied", 1)
		p.watch.denied(r.Context(), who, p.address(r), r.Method+" "+r.URL.Path)
	default:
		p.count(r, "ok", 1)
		if status == http.StatusNotFound {
			p.watch.denied(r.Context(), who, p.address(r), r.Method+" "+r.URL.Path)
		}
	}
}

// triedKey holds, for one request, a key its route read and nobody was given.
type triedKey struct{ key string }

// UnknownKey tells the port that a route read key from the request itself, a
// body or a path, and nobody was given it. A Keyed door calls it, so
// somebody who guesses there is counted and watched whatever the route
// answers. The key is kept nowhere.
func UnknownKey(r *http.Request, key string) {
	if t, ok := r.Context().Value(triedKey{}).(*triedKey); ok && key != "" {
		t.key = key
	}
}

// caller is who the request says it is: a person the door named, or a key.
func (p *Port) caller(r *http.Request) (string, bool) {
	if p.cfg.Kind == People {
		who := strings.TrimSpace(p.cfg.Person(r))
		return who, who != ""
	}
	key := strings.TrimSpace(p.cfg.Key(r))
	return key, key != ""
}

func (p *Port) signIn() string {
	if p.cfg.Kind == People {
		return "Sign in first."
	}
	return "This needs a key."
}

func (p *Port) refuse(w http.ResponseWriter, r *http.Request, status int, message string) {
	if p.cfg.Refuse != nil {
		p.cfg.Refuse(w, r, status, message)
		return
	}
	http.Error(w, message, status)
}

// address is where the caller is, and empty when the proxy did not say.
func (p *Port) address(r *http.Request) string {
	if p.cfg.AddressHeader == "" {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			return ""
		}
		return host
	}
	// The last entry is the one the nearest proxy wrote; a caller can write any before it.
	entries := strings.Split(r.Header.Get(p.cfg.AddressHeader), ",")
	ip := net.ParseIP(strings.TrimSpace(entries[len(entries)-1]))
	if ip == nil {
		return ""
	}
	return ip.String()
}

// headers says who may frame a page, that a file is what it says it is, and
// that a link away names no page. What a route set itself stays.
func (p *Port) headers(h http.Header) {
	if h.Get("X-Content-Type-Options") == "" {
		h.Set("X-Content-Type-Options", "nosniff")
	}
	if p.cfg.Kind != People {
		return
	}
	if h.Get("Referrer-Policy") == "" {
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	}
	switch csp := h.Get("Content-Security-Policy"); {
	case csp == "":
		h.Set("Content-Security-Policy", p.frames+"; base-uri 'self'; object-src 'none'")
	case !strings.Contains(csp, "frame-ancestors"):
		h.Set("Content-Security-Policy", strings.TrimRight(csp, "; ")+"; "+p.frames)
	}
}

func (p *Port) count(r *http.Request, outcome string, n int64) {
	p.auth.Add(contextOf(r), n, metric.WithAttributes(attribute.String("door", string(p.cfg.Kind)), attribute.String("outcome", outcome)))
}
