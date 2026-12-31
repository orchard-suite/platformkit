// Command pagetops checks the top of every page a member lists against the
// suite's rule, for a member that is not written in Go. It opens the pages
// of a member that is already running.
//
//	go tool pagetops -base http://localhost:4100 -file page-tops.json
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"github.com/orchard-suite/platformkit/v3/pagetops"
)

// pairs is a flag given once for each name=value.
type pairs map[string]string

func (p pairs) String() string { return "" }

func (p pairs) Set(s string) error {
	name, value, ok := strings.Cut(s, "=")
	if !ok || name == "" {
		return fmt.Errorf("want name=value, got %q", s)
	}
	p[name] = value
	return nil
}

func main() {
	c := pagetops.Config{Headers: map[string]string{}, Vars: map[string]string{}, Bases: map[string]string{}}
	flag.StringVar(&c.Base, "base", "", "address of the running member")
	flag.StringVar(&c.File, "file", "page-tops.json", "the member's list of pages")
	flag.BoolVar(&c.Write, "write", false, "save what the pages have to the list; a page already on it only gets shorter")
	flag.StringVar(&c.Chrome, "chrome", os.Getenv("CHROME_PATH"), "the browser to open the pages in")
	flag.StringVar(&c.Shots, "shots", "", "a folder to save a picture of each screen to")
	flag.IntVar(&c.Tabs, "tabs", 0, "how many pages are open at once")
	flag.Var(pairs(c.Headers), "header", "a header every request carries, as name=value; may repeat")
	flag.Var(pairs(c.Vars), "var", "a value for a name in braces in a path, as name=value; may repeat")
	flag.Var(pairs(c.Bases), "on", "the address of a server a page names with on, as name=address; may repeat")
	routes, views := pairs{}, pairs{}
	flag.Var(routes, "routes", "the routes that draw a page, as file=pattern, its first group each route; may repeat")
	flag.Var(views, "views", "the views the member has, as file=pattern, its first group each name; may repeat")
	all := flag.Bool("all", false, "say what every page has, not only what is wrong")
	flag.Parse()
	for into, from := range map[*[]string]pairs{&c.Routes: routes, &c.Views: views} {
		for file, pattern := range from {
			names, err := pagetops.Names(file, pattern)
			if err != nil {
				fmt.Fprintln(os.Stderr, "pagetops:", err)
				os.Exit(2)
			}
			*into = append(*into, names...)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	found, err := pagetops.Run(ctx, c)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pagetops:", err)
		os.Exit(2)
	}
	if *all {
		for _, f := range found {
			fmt.Printf("%d\t%d\t%s\t%s\t%s\n", f.Top, len(f.Lines), f.Screen, strings.TrimSpace(f.Page.On+" "+f.Page.Path), strings.Join(f.Lines, " // "))
		}
	}
	said, ok := pagetops.Say(found)
	fmt.Println(said)
	if !ok {
		os.Exit(1)
	}
}
