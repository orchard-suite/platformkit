package guard

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func meter(t *testing.T) func(name, attr, value string) int64 {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	before := otel.GetMeterProvider()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	t.Cleanup(func() { otel.SetMeterProvider(before) })
	return func(name, attr, value string) int64 {
		var rm metricdata.ResourceMetrics
		if err := reader.Collect(context.Background(), &rm); err != nil {
			t.Fatal(err)
		}
		n := int64(-1)
		for _, sm := range rm.ScopeMetrics {
			for _, m := range sm.Metrics {
				if m.Name != name {
					continue
				}
				for _, dp := range m.Data.(metricdata.Sum[int64]).DataPoints {
					if v, _ := dp.Attributes.Value("outcome"); attr == "outcome" && v.AsString() == value {
						n = max(n, 0) + dp.Value
					}
					if v, _ := dp.Attributes.Value("kind"); attr == "kind" && v.AsString() == value {
						n = max(n, 0) + dp.Value
					}
				}
			}
		}
		return n
	}
}

func answer(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

func port(t *testing.T, cfg Config, routes map[string]http.HandlerFunc) *Port {
	t.Helper()
	mux := NewMux()
	for pattern, h := range routes {
		mux.HandleFunc(pattern, h)
	}
	cfg.Service = "acme"
	p, err := New(mux, cfg, quiet)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func get(h http.Handler, method, path string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

const email, jane = "X-Forwarded-Email", "jane@example.com"

func TestAVisitorIsRefusedBeforeTheRouteRuns(t *testing.T) {
	ran := false
	p := port(t, Config{Kind: People, Public: []Door{{Pattern: "GET /healthz", Why: "the platform asks"}}}, map[string]http.HandlerFunc{
		"GET /healthz": answer(200),
		"POST /things": func(http.ResponseWriter, *http.Request) { ran = true },
	})
	for path, want := range map[string]int{"GET /healthz": 200, "POST /things": 401, "GET /things": 401, "GET /nowhere": 401} {
		method, at, _ := strings.Cut(path, " ")
		if got := get(p, method, at).Code; got != want {
			t.Errorf("%s: got %d, want %d", path, got, want)
		}
	}
	if ran {
		t.Error("a route ran for a visitor")
	}
	if got := get(p, "POST", "/things", email, jane).Code; got != 200 || !ran {
		t.Errorf("a signed-in person: got %d", got)
	}
}

func TestAPersonHeaderOpensNothingForMachines(t *testing.T) {
	p := port(t, Config{Kind: Machines}, map[string]http.HandlerFunc{"GET /v1/things": answer(200)})
	if got := get(p, "GET", "/v1/things", email, jane).Code; got != 401 {
		t.Errorf("got %d, want 401", got)
	}
	if got := get(p, "GET", "/v1/things", "Authorization", "Bearer k").Code; got != 200 {
		t.Errorf("got %d, want 200", got)
	}
}

func TestThePublicListHoldsToTheRoutes(t *testing.T) {
	mux := NewMux()
	mux.HandleFunc("GET /healthz", answer(200))
	for name, d := range map[string]Door{"no such route": {Pattern: "GET /gone", Why: "x"}, "no reason": {Pattern: "GET /healthz"}} {
		if _, err := New(mux, Config{Service: "acme", Kind: People, Public: []Door{d}}, quiet); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := New(mux, Config{Service: "acme"}, quiet); err == nil {
		t.Error("a port for nobody: want an error")
	}
}

func TestAChangeFromAnotherSiteIsRefused(t *testing.T) {
	p := port(t, Config{Kind: People}, map[string]http.HandlerFunc{"/things": answer(200)})
	for site, want := range map[string]int{"same-origin": 200, "none": 200, "same-site": 403, "cross-site": 403} {
		if got := get(p, "POST", "/things", email, jane, "Sec-Fetch-Site", site).Code; got != want {
			t.Errorf("%s: got %d, want %d", site, got, want)
		}
	}
	if got := get(p, "GET", "/things", email, jane, "Sec-Fetch-Site", "cross-site").Code; got != 200 {
		t.Errorf("a link from another site: got %d", got)
	}
}

func TestPagesSayWhoMayFrameThem(t *testing.T) {
	p := port(t, Config{Kind: People, FramedBy: []string{"https://desk.example.com"}}, map[string]http.HandlerFunc{
		"/plain": func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "hi") },
		"/own": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Security-Policy", "default-src 'self';")
			w.WriteHeader(200)
		},
		"/shut": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
			w.WriteHeader(200)
		},
	})
	for path, want := range map[string]string{
		"/plain": "frame-ancestors 'self' https://desk.example.com; base-uri 'self'; object-src 'none'",
		"/own":   "default-src 'self'; frame-ancestors 'self' https://desk.example.com",
		"/shut":  "frame-ancestors 'none'",
	} {
		h := get(p, "GET", path, email, jane).Header()
		if got := h.Get("Content-Security-Policy"); got != want {
			t.Errorf("%s: got %q", path, got)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: no nosniff", path)
		}
	}
}

func TestWhoIsLetInAndRefusedIsCounted(t *testing.T) {
	read := meter(t)
	p := port(t, Config{Kind: Machines, Public: []Door{{Pattern: "GET /healthz", Why: "x"}}}, map[string]http.HandlerFunc{
		"GET /healthz": answer(200), "GET /ok": answer(200), "GET /no": answer(403), "GET /bad": answer(401),
	})
	for _, o := range []string{"ok", "refused", "denied"} {
		if n := read("acme.auth", "outcome", o); n != 0 {
			t.Errorf("%s starts at %d, want 0", o, n)
		}
	}
	get(p, "GET", "/healthz")
	get(p, "GET", "/ok")
	for _, path := range []string{"/ok", "/no", "/bad"} {
		get(p, "GET", path, "Authorization", "Bearer k")
	}
	for o, want := range map[string]int64{"ok": 1, "refused": 2, "denied": 1} {
		if n := read("acme.auth", "outcome", o); n != want {
			t.Errorf("%s: got %d, want %d", o, n, want)
		}
	}
}

func TestSomebodyWhoKeepsTryingIsToldOfOnce(t *testing.T) {
	read := meter(t)
	p := port(t, Config{Kind: Machines, AddressHeader: "X-Real-Ip"}, map[string]http.HandlerFunc{"GET /v1/things": answer(401), "GET /v1/no/{id}": answer(403)})
	try := func(address, key string) {
		get(p, "GET", "/v1/things", "Authorization", key, "X-Real-Ip", address)
	}
	for range 50 {
		try("192.0.2.1", "Bearer the-same-dead-key")
	}
	for i := range 50 {
		try("192.0.2.1", fmt.Sprintf("Device a.%d.c", i))
	}
	if n := read("acme.abuse.suspected", "kind", SuspectKeys); n != 0 {
		t.Fatalf("a broken client was suspected %d times", n)
	}
	for i := range 40 {
		try("192.0.2.2", fmt.Sprint("Bearer guess-", i))
	}
	if n := read("acme.abuse.suspected", "kind", SuspectKeys); n != 1 {
		t.Errorf("one guesser: got %d, want 1", n)
	}
	for i := range 70 {
		try(fmt.Sprint("198.51.100.", i), fmt.Sprint("Bearer spread-", i))
	}
	if n := read("acme.abuse.suspected", "kind", SuspectKeys); n != 2 {
		t.Errorf("tries spread over addresses: got %d, want 2", n)
	}
	for i := range 150 {
		get(p, "GET", fmt.Sprint("/v1/no/", i), "Authorization", "Bearer known")
	}
	if n := read("acme.abuse.suspected", "kind", SuspectDoors); n != 1 {
		t.Errorf("a caller refused far and wide: got %d, want 1", n)
	}
}

func TestTheWatchForgetsAndIsBounded(t *testing.T) {
	now := time.Now()
	p := port(t, Config{Kind: Machines}, nil)
	p.watch.now = func() time.Time { return now }
	for i := range 9 {
		p.watch.reaches(keysFromOne, "192.0.2.1", fmt.Sprint(i))
	}
	now = now.Add(window)
	if p.watch.reaches(keysFromOne, "192.0.2.1", "9") {
		t.Error("tries from an earlier window were counted")
	}
	for i := range callersMax + 10 {
		p.watch.reaches(keysFromOne, fmt.Sprint(i), "x")
	}
	if n := len(p.watch.seen); n > callersMax {
		t.Errorf("%d callers kept, want at most %d", n, callersMax)
	}
}

func TestNoLineHoldsAPersonOrAKey(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, nil))
	for _, kind := range []Kind{People, Machines} {
		mux := NewMux()
		mux.HandleFunc("GET /no/{id}", answer(403))
		mux.HandleFunc("GET /bad", answer(401))
		p, err := New(mux, Config{Service: "acme", Kind: kind}, log)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 120 {
			get(p, "GET", fmt.Sprint("/no/", i), email, jane, "Authorization", "Bearer secret-key")
			get(p, "GET", "/bad", email, jane, "Authorization", fmt.Sprint("Bearer secret-", i))
		}
	}
	if !strings.Contains(out.String(), "abuse suspected") {
		t.Fatal("nothing was told")
	}
	if strings.Contains(out.String(), jane) || strings.Contains(out.String(), "secret-") {
		t.Error("a line names a person or a key")
	}
}

func TestTheAddressIsTheProxysWord(t *testing.T) {
	p := port(t, Config{Kind: Machines, AddressHeader: "X-Forwarded-For"}, nil)
	r := httptest.NewRequest("GET", "/", nil)
	for header, want := range map[string]string{"203.0.113.9, 192.0.2.7": "192.0.2.7", "not an address": "", "": ""} {
		r.Header.Set("X-Forwarded-For", header)
		if got := p.address(r); got != want {
			t.Errorf("%q: got %q, want %q", header, got, want)
		}
	}
}

func TestAStreamStillFlushes(t *testing.T) {
	p := port(t, Config{Kind: People}, map[string]http.HandlerFunc{"/stream": func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "a")
		w.(http.Flusher).Flush()
	}})
	if w := get(p, "GET", "/stream", email, jane); !w.Flushed {
		t.Error("the guard hides the stream's flush")
	}
}

func TestAKeyARouteReadItselfIsWatched(t *testing.T) {
	read := meter(t)
	p := port(t, Config{Kind: Machines, Public: []Door{{Pattern: "GET /feed/{key}", Why: "The link carries its key.", Keyed: true}}}, map[string]http.HandlerFunc{
		"GET /feed/{key}": func(w http.ResponseWriter, r *http.Request) {
			UnknownKey(r, r.PathValue("key"))
			w.WriteHeader(http.StatusNotFound)
		},
	})
	for i := range keysFromOne.tries {
		if w := get(p, "GET", fmt.Sprintf("/feed/guess-%d", i)); w.Code != http.StatusNotFound {
			t.Fatalf("the route's own answer: %d", w.Code)
		}
	}
	if n := read("acme.auth", "outcome", "refused"); n != int64(keysFromOne.tries) {
		t.Errorf("refused %d", n)
	}
	if n := read("acme.abuse.suspected", "kind", SuspectKeys); n != 1 {
		t.Errorf("suspected %d", n)
	}
	// Outside a port it does nothing.
	UnknownKey(httptest.NewRequest("GET", "/", nil), "key")
}

func TestAPersonIsWhoTheNamedProxySays(t *testing.T) {
	p := port(t, Config{Kind: People, Person: func(r *http.Request) string { return r.Header.Get("X-Auth-Email") }}, map[string]http.HandlerFunc{"GET /a": answer(200)})
	for header, want := range map[string]int{"X-Auth-Email": 200, "X-Forwarded-Email": 401} {
		r := httptest.NewRequest("GET", "/a", nil)
		r.Header.Set(header, "person@example.com")
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s: %d, want %d", header, w.Code, want)
		}
	}
}
