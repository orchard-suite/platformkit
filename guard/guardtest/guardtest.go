// Package guardtest holds a member's port to refusing whoever it does not
// know.
package guardtest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/orchard-suite/platformkit/v3/guard"
)

// madeUp is a key no member ever gave out.
const madeUp = "Bearer guardtest-made-up-key"

var wildcard = regexp.MustCompile(`\{[^}]*\}`)

// Shut asks for every route of the port as somebody nobody knows, and fails
// for each that answers: with nothing sent, and on a port for machines with a
// made-up key too. Public doors are left alone, except that a keyed one must
// refuse a request that carries nothing.
//
// Give it the port as the member serves it, with every optional route on.
func Shut(t *testing.T, p *guard.Port) {
	t.Helper()
	for _, leak := range leaks(p) {
		t.Error(leak)
	}
}

func leaks(p *guard.Port) []string {
	var found []string
	tell := func(format string, a ...any) { found = append(found, fmt.Sprintf(format, a...)) }
	public := map[string]guard.Door{}
	for _, d := range p.Public() {
		public[d.Pattern] = d
	}
	for _, pattern := range p.Mux().Patterns() {
		d, open := public[pattern]
		if open && !d.Keyed {
			continue
		}
		for _, req := range Requests(pattern) {
			res := ask(p, req, "")
			if open {
				if res.Code < 400 || res.Code >= 500 {
					tell("%s checks a key of its own and answered %d to a request that carries none", pattern, res.Code)
				}
				continue
			}
			if !refused(res.Code) {
				tell("%s answered %d to somebody nobody knows", pattern, res.Code)
			}
			if p.Kind() == guard.Machines {
				if res := ask(p, req, madeUp); !refused(res.Code) {
					tell("%s answered %d to a made-up key", pattern, res.Code)
				}
			}
		}
	}
	return found
}

// Requests is a method and a path for each way a pattern can be asked for.
func Requests(pattern string) []string {
	method, path, ok := strings.Cut(pattern, " ")
	if !ok {
		method, path = "", pattern
	}
	path = strings.TrimSpace(path)
	if i := strings.Index(path, "/"); i > 0 {
		path = path[i:]
	}
	path = wildcard.ReplaceAllString(strings.ReplaceAll(path, "{$}", ""), "x")
	if method != "" {
		return []string{method + " " + path}
	}
	return []string{"GET " + path, "POST " + path}
}

func refused(code int) bool { return code == http.StatusUnauthorized || code == http.StatusForbidden }

func ask(h http.Handler, request, key string) *httptest.ResponseRecorder {
	method, path, _ := strings.Cut(request, " ")
	r := httptest.NewRequest(method, path, nil)
	if key != "" {
		r.Header.Set("Authorization", key)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
