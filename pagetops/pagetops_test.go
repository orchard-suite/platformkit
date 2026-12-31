package pagetops

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const shell = `<!doctype html><meta name=viewport content="width=device-width"><style>body{margin:0;font:16px/20px sans-serif}h1,p{margin:0 0 8px}nav{height:40px}</style><nav>The app</nav><main>%s</main>`

func init() { missing = 6 * time.Second }

const good = `<h1>Orders</h1><p>12 open</p><p><button>Filter</button> <button>Sort</button></p>`

// pages serves each body in the shell, and check runs the list over them.
func check(t *testing.T, bodies map[string]string, list string, write bool) (string, bool, string) {
	t.Helper()
	if FindChrome(os.Getenv("CHROME_PATH")) == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome in CI")
		}
		t.Skip("no Chrome here")
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := bodies[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, shell, body)
	}))
	defer s.Close()
	file := filepath.Join(t.TempDir(), "page-tops.json")
	if err := os.WriteFile(file, []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}
	found, err := Run(t.Context(), Config{Base: s.URL, File: file, Write: write, Chrome: os.Getenv("CHROME_PATH")})
	if err != nil {
		t.Fatal(err)
	}
	said, ok := Say(found)
	raw, _ := os.ReadFile(file)
	return said, ok, string(raw)
}

func entry(path string, lines int, starts, owed string) string {
	return fmt.Sprintf(`{"path":%q,"for":"the orders","at":".it","wide":{"above":%d,"starts":%q},"phone":{"above":%d,"starts":%q},"owed":%q}`, path, lines, starts, lines, starts, owed)
}

func TestPages(t *testing.T) {
	t.Parallel()
	const table = `<table class=it><tr><td>Order 41 from Ada</table>`
	bodies := map[string]string{
		"/good":      good + table,
		"/alert":     `<div role=alert>One line. <button>Close</button></div>` + good + table,
		"/hidden":    good + `<p hidden>gone</p><p style="position:absolute;width:1px;height:1px;overflow:hidden">for a reader</p>` + table,
		"/loose":     good + `<div class=it style="display:contents"><p hidden>no</p><p>Order from Ada</p></div>`,
		"/beside":    `<div style="display:flex"><nav style="height:600px">One<br>Two<br>Three</nav><div>` + good + table + `</div></div>`,
		"/set":       `<h1>Orders</h1><p>12 open</p><p><label style="display:inline-block">Who<br><input></label> <a href="/" style="display:inline-block">4<br>Mine</a></p>` + table,
		"/font":      `<h1>Orders</h1><div style="display:flex;flex-wrap:wrap;gap:8px;font-family:Verdana,DejaVu Sans"><div>Every order of this week</div><div>Back to the front desk now</div></div><p>12 open</p>` + table,
		"/late":      good + `<script>setTimeout(()=>document.querySelector('main').insertAdjacentHTML('beforeend','<table class=it><tr><td>Order from Ada</table>'),2500)</script>`,
		"/drawer":    good + `<p>four</p><p>five</p><div role=dialog style="position:fixed;top:400px;left:0;right:0;bottom:0">` + good + table + `</div>`,
		"/busy":      good + `<table class=it><tr><td>Order from Ada<td aria-busy=true></table>`,
		"/tallalert": `<div role=alert><p>One.</p><p>Two.</p></div>` + good + table,
		"/added":     good + `<p>A new helpful sentence</p>` + table,
		"/inside":    good + `<div class=it><p>Start here</p><p>Order from Ada</p></div>`,
		"/low":       `<h1 style="margin-bottom:400px">Orders</h1>` + table,
		"/unmarked":  good + `<table><tr><td>Order</table>`,
		"/title":     `<div class=it>` + good + `</div>`,
		"/owed":      good + `<p>four</p><p>five</p>` + table,
	}
	holds := []string{"/good", "/set", "/alert", "/hidden", "/loose", "/beside", "/font", "/late", "/busy", "/drawer"}
	list := []string{}
	for _, p := range holds {
		list = append(list, entry(p, 3, "order from ada", ""))
	}
	list = append(list, entry("/owed", 5, "order", "WORK-1"))
	if said, ok, _ := check(t, bodies, `{"pages":[`+strings.Join(list, ",")+`]}`, false); !ok {
		t.Errorf("these hold:\n%s", said)
	}

	fails := map[string]string{
		"/tallalert": "5 lines sit above",
		"/added":     "4 lines sit above the orders, and it had 3",
		"/inside":    `starts with "start here order from ada"`,
		"/low":       "below the top third",
		"/unmarked":  "nothing on the page is what the list says it is for; it says \"Orders",
		"/title":     "at holds the page's title",
		"/gone":      "answered 404",
	}
	list = nil
	for p := range fails {
		list = append(list, entry(p, 3, "order from ada", ""))
	}
	said, _, _ := check(t, bodies, `{"pages":[`+strings.Join(list, ",")+`]}`, false)
	for p, want := range fails {
		for _, on := range []string{"wide", "phone"} {
			_, rest, _ := strings.Cut(said, p+", "+on+":\n")
			part, _, _ := strings.Cut(rest, ":\n")
			if !strings.Contains(part, want) {
				t.Errorf("%s on %s does not say %q", p, on, want)
			}
		}
	}
	if t.Failed() {
		t.Log(said)
	}
}

func TestWriteNeverRaises(t *testing.T) {
	t.Parallel()
	bodies := map[string]string{"/a": good + `<ul class=it><li>Order from Ada</ul>`}
	for name, c := range map[string]struct {
		had, want string
		ok        bool
	}{
		"a new page is written":   {`{"path":"/a","for":"the orders","at":".it"}`, `"starts": "order from ada"`, true},
		"a shorter page lowers":   {entry("/a", 5, "order from ada", ""), `"above": 3`, true},
		"a taller page is a rise": {entry("/a", 2, "order from ada", ""), `"above": 2`, false},
	} {
		if said, ok, raw := check(t, bodies, `{"pages":[`+c.had+`]}`, true); ok != c.ok || !strings.Contains(raw, c.want) {
			t.Errorf("%s: want %s in\n%s\n%s", name, c.want, raw, said)
		}
	}
}

func TestRoutes(t *testing.T) {
	t.Parallel()
	l := List{
		Pages:    []Page{{Path: "/", View: "list"}, {Path: "/orders/{order}?tab=lines"}, {Path: "/files/a/b"}},
		NotPages: map[string]string{"GET /healthz": "a probe"},
	}
	if err := unlisted(l, []string{"GET /{$}", "GET /orders/{id}", "GET /files/{path...}", "GET /healthz"}, []string{"list"}); err != nil {
		t.Error(err)
	}
	if err := unlisted(l, []string{"GET /orders", "GET /{$}"}, []string{"map"}); err == nil || !strings.Contains(err.Error(), "GET /orders, map.") {
		t.Errorf("an unlisted route or view passes: %v", err)
	}
}

func TestWordsKeepNoDay(t *testing.T) {
	t.Parallel()
	if a, b := words("Wed, Dec 30: 4 orders"), words("Thursday 1 January: 12 orders"); a != b || a != "orders" {
		t.Errorf("%q and %q", a, b)
	}
}
