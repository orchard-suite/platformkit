package guardtest

import (
	"io"
	"log/slog"
	"net/http"
	"slices"
	"testing"

	"github.com/orchard-suite/platformkit/v3/guard"
)

func TestRequestsFillsAPattern(t *testing.T) {
	for pattern, want := range map[string][]string{
		"GET /a/{id}/b":          {"GET /a/x/b"},
		"GET /{$}":               {"GET /"},
		"/files/{path...}":       {"GET /files/x", "POST /files/x"},
		"PUT docs.example.com/a": {"PUT /a"},
		"/":                      {"GET /", "POST /"},
	} {
		if got := Requests(pattern); !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", pattern, got, want)
		}
	}
}

func TestShutFindsEveryRouteThatAnswers(t *testing.T) {
	answer := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
	}
	judges := func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer real" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}
	mux := guard.NewMux()
	mux.HandleFunc("GET /healthz", answer(200))
	mux.HandleFunc("POST /hook", answer(400))
	mux.HandleFunc("POST /open-hook", answer(202))
	mux.HandleFunc("GET /v1/things", judges)
	mux.HandleFunc("GET /v1/forgot", answer(200))
	p, err := guard.New(mux, guard.Config{Service: "acme", Kind: guard.Machines, Public: []guard.Door{
		{Pattern: "GET /healthz", Why: "the platform asks"},
		{Pattern: "POST /hook", Why: "its signature is its key", Keyed: true},
		{Pattern: "POST /open-hook", Why: "its signature is its key", Keyed: true},
	}}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	got := leaks(p)
	want := []string{
		"POST /open-hook checks a key of its own and answered 202 to a request that carries none",
		"GET /v1/forgot answered 200 to a made-up key",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
