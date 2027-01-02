package pagetops

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// browser is one headless Chrome, spoken to over its debugging pipe: JSON
// messages that end in a zero byte, in on its file 3 and out on its file 4.
// No port is opened, so nothing else on the machine can reach it.
type browser struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	home string
	done chan struct{}

	mu      sync.Mutex
	next    int
	waiting map[int]chan answer
	// tabs hears each event of a session.
	tabs map[string]func(method string, params json.RawMessage)
}

type answer struct {
	Result json.RawMessage
	Err    error
}

// FindChrome is the Chrome or Chromium of this machine: named, else in the
// usual places. "" when there is none.
func FindChrome(named string) string {
	if named != "" {
		return named
	}
	if runtime.GOOS == "darwin" {
		for _, p := range []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		} {
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "chrome", "microsoft-edge"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

func startBrowser(path string) (*browser, error) {
	home, err := os.MkdirTemp("", "pagetops-")
	if err != nil {
		return nil, err
	}
	toRead, toWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	fromRead, fromWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(path, "--headless=new", "--remote-debugging-pipe", "--user-data-dir="+filepath.Join(home, "profile"),
		"--no-first-run", "--no-default-browser-check", "--disable-extensions", "--disable-background-networking",
		// Several tabs draw at once, and Chrome gives all but one the
		// machine's spare time. A busy machine has none, so they never drew.
		"--disable-renderer-backgrounding", "--disable-backgrounding-occluded-windows", "--disable-background-timer-throttling",
		"--disable-sync", "--mute-audio", "--hide-scrollbars", "--force-color-profile=srgb", "--no-sandbox",
		// A page is measured from what the member serves, never from the internet.
		"--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE localhost , EXCLUDE 127.0.0.1 , EXCLUDE [::1]", "about:blank")
	cmd.ExtraFiles = []*os.File{toRead, fromWrite}
	b := &browser{cmd: cmd, in: toWrite, home: home, done: make(chan struct{}), waiting: map[int]chan answer{}, tabs: map[string]func(string, json.RawMessage){}}
	if err := cmd.Start(); err != nil {
		os.RemoveAll(home)
		return nil, fmt.Errorf("start %s: %w", path, err)
	}
	toRead.Close()
	fromWrite.Close()
	go b.listen(fromRead)
	return b, nil
}

func (b *browser) listen(from io.ReadCloser) {
	defer from.Close()
	defer close(b.done)
	r := bufio.NewReaderSize(from, 1<<16)
	for {
		line, err := r.ReadBytes(0)
		if err != nil {
			break
		}
		var m struct {
			ID        int             `json:"id"`
			Method    string          `json:"method"`
			SessionID string          `json:"sessionId"`
			Params    json.RawMessage `json:"params"`
			Result    json.RawMessage `json:"result"`
			Error     *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(line[:len(line)-1], &m) != nil {
			continue
		}
		b.mu.Lock()
		if m.ID != 0 {
			if ch := b.waiting[m.ID]; ch != nil {
				delete(b.waiting, m.ID)
				a := answer{Result: m.Result}
				if m.Error != nil {
					a.Err = errors.New(m.Error.Message)
				}
				ch <- a
			}
		} else if hear := b.tabs[m.SessionID]; hear != nil {
			hear(m.Method, m.Params)
		}
		b.mu.Unlock()
	}
	b.mu.Lock()
	for id, ch := range b.waiting {
		delete(b.waiting, id)
		ch <- answer{Err: errors.New("the browser closed")}
	}
	b.mu.Unlock()
}

func (b *browser) call(ctx context.Context, session, method string, params, into any) error {
	b.mu.Lock()
	b.next++
	id := b.next
	ch := make(chan answer, 1)
	b.waiting[id] = ch
	msg := map[string]any{"id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	if session != "" {
		msg["sessionId"] = session
	}
	raw, err := json.Marshal(msg)
	if err == nil {
		_, err = b.in.Write(append(raw, 0))
	}
	if err != nil {
		delete(b.waiting, id)
	}
	b.mu.Unlock()
	if err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	select {
	case a := <-ch:
		if a.Err != nil {
			return fmt.Errorf("%s: %w", method, a.Err)
		}
		if into != nil {
			return json.Unmarshal(a.Result, into)
		}
		return nil
	case <-ctx.Done():
		b.mu.Lock()
		delete(b.waiting, id)
		b.mu.Unlock()
		return fmt.Errorf("%s: %w", method, ctx.Err())
	}
}

func (b *browser) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = b.call(ctx, "", "Browser.close", nil, nil)
	b.in.Close()
	select {
	case <-b.done:
	case <-ctx.Done():
		_ = b.cmd.Process.Kill()
	}
	_ = b.cmd.Wait()
	os.RemoveAll(b.home)
}

// fonts is the script that gives a page the check's fonts.
var fonts = sync.OnceValue(func() string {
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("(%s)(%q, %q)", fontsJS, b64(sans), b64(mono))
})

func origin(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return address
	}
	return u.Scheme + "://" + u.Host
}

// screen is a size a page is opened at.
type screen struct {
	Name          string
	Width, Height int
	Phone         bool
}

// measured is what measure.js answers.
type measured struct {
	Top   int      `json:"top"`
	Above []string `json:"above"`
	First string   `json:"first"`
	Title bool     `json:"title"`
	Busy  bool     `json:"busy"`
}

// errNoMark is a page that came to rest and shows nothing at its selector.
var errNoMark = errors.New("nothing on the page is what the list says it is for")

// visit is a place of its own for pages opened one after another: they share
// the files they load, and read clears what one page left for the next.
func (b *browser) visit(ctx context.Context) (string, error) {
	var made struct {
		ID string `json:"browserContextId"`
	}
	err := b.call(ctx, "", "Target.createBrowserContext", nil, &made)
	return made.ID, err
}

// missing is how long a page has to draw what it is for. A machine at work
// on other things draws slowly, and only a page with a fault waits it out.
var missing = 30 * time.Second

// read opens one address on one screen and measures its top once the page
// has stopped moving: nothing on the wire and the same answer for a while.
func (b *browser) read(ctx context.Context, visit, address, at string, headers map[string]string, s screen, shot string) (*measured, error) {
	ctx, cancel := context.WithTimeout(ctx, missing+30*time.Second)
	defer cancel()
	var made struct {
		TargetID  string `json:"targetId"`
		SessionID string `json:"sessionId"`
	}
	if err := b.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": visit}, &made); err != nil {
		return nil, err
	}
	defer func() {
		done, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = b.call(done, "", "Target.closeTarget", map[string]any{"targetId": made.TargetID}, nil)
	}()
	if err := b.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": made.TargetID, "flatten": true}, &made); err != nil {
		return nil, err
	}
	var mu sync.Mutex
	open := map[string]bool{}
	status := 0
	var refused []string
	b.mu.Lock()
	b.tabs[made.SessionID] = func(method string, params json.RawMessage) {
		var p struct {
			RequestID string `json:"requestId"`
			Type      string `json:"type"`
			Response  struct {
				Status int    `json:"status"`
				URL    string `json:"url"`
			} `json:"response"`
		}
		switch method {
		case "Network.requestWillBeSent", "Network.responseReceived", "Network.loadingFinished", "Network.loadingFailed":
			_ = json.Unmarshal(params, &p)
		default:
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "Network.requestWillBeSent":
			open[p.RequestID] = true
		case "Network.responseReceived":
			if p.Type == "Document" && status == 0 {
				status = p.Response.Status
			}
			if p.Response.Status >= 400 && len(refused) < 5 {
				refused = append(refused, fmt.Sprintf("%d %s", p.Response.Status, p.Response.URL))
			}
			// A stream stays open for as long as the page does.
			if p.Type == "EventSource" {
				delete(open, p.RequestID)
			}
		default:
			delete(open, p.RequestID)
		}
	}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.tabs, made.SessionID)
		b.mu.Unlock()
	}()
	selector, err := json.Marshal(at)
	if err != nil {
		return nil, err
	}
	do := func(method string, params any) error { return b.call(ctx, made.SessionID, method, params, nil) }
	extra := map[string]string{}
	for k, v := range headers {
		extra[k] = v
	}
	for _, step := range []struct {
		method string
		params any
	}{
		{"Storage.clearDataForOrigin", map[string]any{"origin": origin(address), "storageTypes": "cookies,local_storage,indexeddb,cache_storage,service_workers"}},
		{"Network.enable", nil},
		{"Page.enable", nil},
		{"Network.setExtraHTTPHeaders", map[string]any{"headers": extra}},
		{"Emulation.setDeviceMetricsOverride", map[string]any{"width": s.Width, "height": s.Height, "deviceScaleFactor": 1, "mobile": s.Phone}},
		{"Emulation.setTouchEmulationEnabled", map[string]any{"enabled": s.Phone}},
		{"Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{{"name": "prefers-reduced-motion", "value": "reduce"}, {"name": "prefers-color-scheme", "value": "light"}}}},
		{"Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": fonts()}},
		{"Page.navigate", map[string]any{"url": address}},
	} {
		if err := do(step.method, step.params); err != nil {
			return nil, err
		}
	}
	const every, still, patience = 100 * time.Millisecond, 5, 8 * time.Second
	var last *measured
	same := 0
	began := time.Now()
	for {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("the page never came to rest: %w", ctx.Err())
		case <-time.After(every):
		}
		var got struct {
			Result struct {
				Value *measured `json:"value"`
			} `json:"result"`
			Exception *struct {
				Text      string `json:"text"`
				Exception struct {
					Description string `json:"description"`
				} `json:"exception"`
			} `json:"exceptionDetails"`
		}
		if err := b.call(ctx, made.SessionID, "Runtime.evaluate", map[string]any{"expression": "(" + measureJS + ")(" + string(selector) + ")", "returnByValue": true}, &got); err != nil {
			// The page is on its way to another document.
			same = 0
			continue
		}
		if got.Exception != nil {
			return nil, fmt.Errorf("measure: %s %s", got.Exception.Text, got.Exception.Exception.Description)
		}
		mu.Lock()
		quiet, code := len(open) == 0, status
		mu.Unlock()
		if code >= 400 {
			return nil, fmt.Errorf("the page answered %d", code)
		}
		now := got.Result.Value
		// A page may draw its mark late, or show for good a part that says it is busy.
		waited := time.Since(began) > patience
		// A page that polls or streams is never quiet: a longer stillness will do.
		need := still
		if !quiet {
			need = 6 * still
		}
		if (now == nil) == (last == nil) && (now == nil || (!now.Busy || waited) && now.Top == last.Top && len(now.Above) == len(last.Above) && now.First == last.First) {
			same++
		} else {
			same = 0
		}
		last = now
		if now == nil && time.Since(began) < missing {
			continue
		}
		if same < need {
			continue
		}
		if shot != "" {
			if err := b.shoot(ctx, made.SessionID, shot); err != nil {
				return nil, err
			}
		}
		if now == nil {
			mu.Lock()
			said := slices.Clone(refused)
			mu.Unlock()
			return nil, fmt.Errorf("%w; it says %q%s", errNoMark, b.words(ctx, made.SessionID), strings.Join(append([]string{""}, said...), "; "))
		}
		return now, nil
	}
}

// words is the start of what a page says, so a page that failed names its fault.
func (b *browser) words(ctx context.Context, session string) string {
	var got struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := b.call(ctx, session, "Runtime.evaluate", map[string]any{"expression": `(document.querySelector('main') ?? document.body).innerText.replace(/\s+/g, ' ').trim().slice(0, 240)`, "returnByValue": true}, &got); err != nil {
		return err.Error()
	}
	return got.Result.Value
}

func (b *browser) shoot(ctx context.Context, session, path string) error {
	var got struct {
		Data []byte `json:"data"`
	}
	if err := b.call(ctx, session, "Page.captureScreenshot", map[string]any{"format": "png"}, &got); err != nil {
		return err
	}
	return os.WriteFile(path, got.Data, 0o644)
}
