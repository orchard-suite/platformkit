// Package pagetops holds the top of every page a member draws to the
// suite's rule: the top third of a screen shows what the page is for.
//
// A member lists its pages, each with a selector for the part that is what
// the page is for. The check opens every page on a computer's screen and on
// a phone's, and fails one where that part starts below the top third, one
// with more than a title, a line of facts, and a line of controls above it,
// and one that gained a line since the list was written, above the part or
// inside its top. One alert of one line is let through.
//
// The list is a JSON file in the member's repository (List). Write lowers
// what it says when a page got shorter, and adds what a new page has; it
// never raises a page, so an addition fails until it moves.
package pagetops

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

//go:embed fonts.js
var fontsJS string

//go:embed fonts/sans.woff2
var sans []byte

//go:embed fonts/mono.woff2
var mono []byte

//go:embed measure.js
var measureJS string

// MostLines is the most a page puts above what it is for: its title, a line
// of facts, and a line of controls.
const MostLines = 3

// Top is the top of a page on one screen, as it is today.
type Top struct {
	// At is the selector on this screen, when it is not the page's own.
	At string `json:"at,omitempty"`
	// Above is how many lines sit above what the page is for.
	Above int `json:"above"`
	// Starts is its first words as they are drawn, without numbers and days:
	// three of them, or fewer where what comes next changes with the data.
	Starts string `json:"starts"`
}

// Page is one page of a member's list.
type Page struct {
	// Path is the page's address, its query with it. A name in braces, such
	// as {incident}, is filled from Config.Vars.
	Path string `json:"path"`
	// On names the server the page is on, for a member with more than one.
	On string `json:"on,omitempty"`
	// View names the member's view the page draws, for a member whose views
	// share one route.
	View string `json:"view,omitempty"`
	// For says what the page is for, in a few words.
	For string `json:"for"`
	// At is the CSS selector of that part. The first one shown is taken.
	At string `json:"at"`
	// Wide and Phone are nil until the page is written the first time.
	Wide  *Top `json:"wide,omitempty"`
	Phone *Top `json:"phone,omitempty"`
	// Owed names the work item that brings a page inside the rule. The page
	// may break it until then, and may not get worse.
	Owed string `json:"owed,omitempty"`
}

// List is a member's pages, and the routes and views that are not pages with why.
type List struct {
	Pages    []Page            `json:"pages"`
	NotPages map[string]string `json:"notPages,omitempty"`
}

// Config is one run of the check.
type Config struct {
	// Base is the address of the running member. Bases names more of them,
	// by the name a page says it is on.
	Base  string
	Bases map[string]string
	// File is the member's list.
	File string
	// Headers go with every request, such as the front door's.
	Headers map[string]string
	// Vars fill the names in braces in a page's path.
	Vars map[string]string
	// Routes are the member's routes that answer a page, as Go's ServeMux
	// writes them. Each must be on the list, or be named as no page.
	Routes []string
	// Views are the names of the member's views. Each must be the view of a
	// page on the list, or be named as no page.
	Views []string
	// Write saves what the pages have to the list, and never raises one. What
	// is still wrong with a page once it is saved is still a fault.
	Write bool
	// Chrome is the browser's path; "" looks for one.
	Chrome string
	// Shots is a folder each screen is saved to as a picture; "" saves none.
	Shots string
	// Tabs is how many pages are open at once; 0 is six.
	Tabs int
}

// Found is one page as one screen shows it.
type Found struct {
	Page   Page
	Screen string
	// Read is whether the page came to rest and was measured.
	Read bool
	// Top is where what the page is for starts, in pixels from the top of
	// the screen, and Third is where the top third ends.
	Top, Third int
	// Lines is each line above it, as its words.
	Lines []string
	// Starts is the first words of what the page is for.
	Starts string
	// Faults are what is wrong, each a sentence.
	Faults []string
	// titled is whether what the page is for holds the page's title.
	titled bool
}

var screens = []screen{
	{Name: "wide", Width: 1280, Height: 800},
	{Name: "phone", Width: 390, Height: 844, Phone: true},
}

// ReadList reads a member's list.
func ReadList(file string) (List, error) {
	var l List
	raw, err := os.ReadFile(file)
	if err != nil {
		return l, err
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return l, fmt.Errorf("%s: %w", file, err)
	}
	seen := map[string]bool{}
	for _, p := range l.Pages {
		if p.Path == "" || p.For == "" || p.At == "" {
			return l, fmt.Errorf("%s: a page needs its path, what it is for, and where that is (at): %+v", file, p)
		}
		if seen[p.On+" "+p.Path] {
			return l, fmt.Errorf("%s: %s is listed twice", file, p.Path)
		}
		seen[p.On+" "+p.Path] = true
	}
	return l, nil
}

var changing = regexp.MustCompile(`(?i)[0-9]+|\b(?:mon|tues?|wed(?:nes)?|thu(?:rs)?|fri|sat(?:ur)?|sun)(?:day)?\b|\b(?:jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sept?(?:ember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)\b|\b(?:am|pm|today|yesterday|tomorrow|ago)\b`)

// kept is how many first words the list keeps: a part put above the data
// changes them all, and past them the data itself speaks.
const kept = 3

// words keeps what a page says whatever the day: numbers and dates go.
func words(s string) string {
	s = changing.ReplaceAllString(s, "")
	out := []string{}
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !('a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || r > 127) }) {
		if len(w) > 1 {
			out = append(out, strings.ToLower(w))
		}
	}
	return few(strings.Join(out, " "), kept+2)
}

// few is the first n words of s.
func few(s string, n int) string {
	w := strings.Fields(s)
	return strings.Join(w[:min(n, len(w))], " ")
}

// Run opens every page and answers what each screen shows. An error is a run
// that could not be made; what is wrong with a page is in its Faults.
func Run(ctx context.Context, c Config) ([]Found, error) {
	list, err := ReadList(c.File)
	if err != nil {
		return nil, err
	}
	if err := unlisted(list, c.Routes, c.Views); err != nil {
		return nil, err
	}
	path := FindChrome(c.Chrome)
	if path == "" {
		return nil, errors.New("no Chrome on this machine to open the pages in")
	}
	b, err := startBrowser(path)
	if err != nil {
		return nil, err
	}
	defer b.close()
	if c.Shots != "" {
		if err := os.MkdirAll(c.Shots, 0o755); err != nil {
			return nil, err
		}
	}
	found := make([]Found, len(list.Pages)*len(screens))
	jobs := make(chan int)
	var wg sync.WaitGroup
	tabs := c.Tabs
	if tabs <= 0 {
		tabs = 6
	}
	for range tabs {
		wg.Go(func() {
			visit, err := b.visit(ctx)
			for i := range jobs {
				if err != nil {
					found[i] = Found{Page: list.Pages[i/len(screens)], Screen: screens[i%len(screens)].Name, Faults: []string{err.Error()}}
					continue
				}
				found[i] = one(ctx, b, visit, c, list.Pages[i/len(screens)], screens[i%len(screens)])
			}
		})
	}
	for i := range found {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	if c.Write {
		if err := write(c.File, list, found); err != nil {
			return nil, err
		}
		for i := range found {
			if f := &found[i]; f.Read {
				f.Page = list.Pages[i/len(screens)]
				f.Faults = judge(f.Page, *f, f.titled)
			}
		}
	}
	return found, nil
}

func one(ctx context.Context, b *browser, visit string, c Config, p Page, s screen) Found {
	f := Found{Page: p, Screen: s.Name, Third: s.Height / 3}
	base := c.Base
	if p.On != "" {
		base = c.Bases[p.On]
		if base == "" {
			f.Faults = append(f.Faults, fmt.Sprintf("is on %q, which this run was given no address for", p.On))
			return f
		}
	}
	at := p.Path
	for k, v := range c.Vars {
		at = strings.ReplaceAll(at, "{"+k+"}", v)
	}
	shot := ""
	if c.Shots != "" {
		name := strings.Trim(regexp.MustCompile(`[^A-Za-z0-9]+`).ReplaceAllString(p.On+"_"+p.Path, "_"), "_")
		if name == "" {
			name = "home"
		}
		shot = filepath.Join(c.Shots, name+"."+s.Name+".png")
	}
	where := p.At
	if t := p.top(s.Name); t != nil && t.At != "" {
		where = t.At
	}
	m, err := b.read(ctx, visit, strings.TrimRight(base, "/")+at, where, c.Headers, s, shot)
	if err != nil {
		f.Faults = append(f.Faults, err.Error())
		return f
	}
	f.Read = true
	f.Top, f.Lines, f.Starts = m.Top, m.Above, words(m.First)
	f.titled = m.Title
	f.Faults = judge(p, f, f.titled)
	return f
}

// top is the page's top on one screen.
func (p *Page) top(on string) *Top {
	if on == "phone" {
		return p.Phone
	}
	return p.Wide
}

// judge says what is wrong with a page on one screen.
func judge(p Page, f Found, title bool) []string {
	var faults []string
	n := len(f.Lines)
	if title {
		faults = append(faults, "at holds the page's title: name what the page is for, under the title")
	}
	if p.Owed == "" {
		if f.Top > f.Third {
			faults = append(faults, fmt.Sprintf("%s starts %d pixels down, below the top third (%d)", p.For, f.Top, f.Third))
		}
		if n > MostLines {
			faults = append(faults, fmt.Sprintf("%d lines sit above %s, and %d is the most: a title, a line of facts, a line of controls", n, p.For, MostLines))
		}
	}
	was := p.top(f.Screen)
	if was == nil || was.Starts == "" && was.Above == 0 {
		return append(faults, "the list does not say what the page has today: run the check once with write")
	}
	if n > was.Above {
		faults = append(faults, fmt.Sprintf("%d lines sit above %s, and it had %d", n, p.For, was.Above))
	}
	if !strings.HasPrefix(f.Starts+" ", strings.TrimSpace(was.Starts)+" ") && was.Starts != "" {
		faults = append(faults, fmt.Sprintf("%s starts with %q, and it started with %q", p.For, f.Starts, was.Starts))
	}
	return faults
}

// unlisted fails when a route or a view that draws a page is not on the list.
func unlisted(l List, routes, views []string) error {
	var missing []string
	for _, r := range routes {
		if _, ok := l.NotPages[r]; ok {
			continue
		}
		re := regexp.QuoteMeta(strings.TrimPrefix(r, "GET "))
		re = strings.ReplaceAll(re, `\{\$\}`, "")
		re = regexp.MustCompile(`\\\{[^}]*\\\.\\\.\\\.\\\}`).ReplaceAllString(re, ".+")
		re = regexp.MustCompile(`\\\{[^}]*\\\}`).ReplaceAllString(re, "[^/]+")
		m := regexp.MustCompile("^" + re + "$")
		if !slices.ContainsFunc(l.Pages, func(p Page) bool {
			path, _, _ := strings.Cut(p.Path, "?")
			return m.MatchString(path)
		}) {
			missing = append(missing, r)
		}
	}
	for _, v := range views {
		if _, ok := l.NotPages[v]; !ok && !slices.ContainsFunc(l.Pages, func(p Page) bool { return p.View == v }) {
			missing = append(missing, v)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("these draw a page that is not on the list, so nothing holds its top: %s. Add each to pages, or to notPages with why", strings.Join(missing, ", "))
	}
	return nil
}

// Names are what pattern's first group reads in a file of the member's code,
// each once: its routes, or its views. None at all is an error, since a
// pattern that no longer reads the file would hold nothing.
func Names(file, pattern string) ([]string, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	src, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, m := range re.FindAllStringSubmatch(string(src), -1) {
		if len(m) > 1 && !slices.Contains(names, m[1]) {
			names = append(names, m[1])
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%s names nothing that %s finds", file, pattern)
	}
	return names, nil
}

// write saves what the pages have. A page already on the list only gets
// shorter, and keeps its first words; one with no top yet is written as it
// is. To write a page anew, a person takes its top out of the list.
func write(file string, l List, found []Found) error {
	for i, f := range found {
		if !f.Read {
			continue
		}
		p := &l.Pages[i/len(screens)]
		had := p.top(f.Screen)
		now := &Top{Above: len(f.Lines), Starts: few(f.Starts, kept)}
		if had != nil {
			now.At = had.At
			if had.Starts != "" || had.Above != 0 {
				now.Above, now.Starts = min(had.Above, now.Above), had.Starts
			}
		}
		if f.Screen == "phone" {
			p.Phone = now
		} else {
			p.Wide = now
		}
	}
	// A selector reads as it is typed: > stays >.
	var out strings.Builder
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(l); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(out.String()), 0o644)
}

// Say is what a person or an agent reads of a run: each fault under its
// page, with the lines that sit above, or one line when nothing is wrong.
func Say(found []Found) (string, bool) {
	var out strings.Builder
	bad := 0
	for _, f := range found {
		if len(f.Faults) == 0 {
			continue
		}
		bad++
		fmt.Fprintf(&out, "%s, %s:\n", strings.TrimSpace(f.Page.On+" "+f.Page.Path), f.Screen)
		for _, s := range f.Faults {
			fmt.Fprintf(&out, "  - %s\n", s)
		}
		for i, line := range f.Lines {
			fmt.Fprintf(&out, "    %d. %s\n", i+1, line)
		}
	}
	if bad == 0 {
		return fmt.Sprintf("page tops: %d pages hold on both screens", len(found)/len(screens)), true
	}
	out.WriteString("\nThe top third of a page shows what the page is for (ORC-4030). Move what you added below it, into a menu, or onto a line that is already there. An alert is one line.\n")
	return out.String(), false
}
