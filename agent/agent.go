// Package agent names the coding agent a command runs under, so a command
// that asks for something in a person's name can say that their agent asked.
//
// The name is the agent's own word, read from the variables each agent sets
// for the commands it starts. It is a label to show beside the person, and
// never proof of anything: grant nothing on it.
package agent

import (
	"strings"
	"unicode"
)

// Header is the header a hub reads the agent's name from, beside a person's
// own token.
const Header = "x-orrery-agent"

// Var is the variable every agent may name itself in: a program, then often
// its version, such as claude-code_2-1-0_agent.
const Var = "AI_AGENT"

// maxName bounds a name read from Var.
const maxName = 60

// known are the agents a variable of their own gives away. The first that
// fits wins, so an agent that others start stands before the ones that start
// it: a command two agents hold is the inner one's.
var known = []struct {
	name string
	vars []string
}{
	{"Codex", []string{"CODEX_THREAD_ID", "CODEX_CI", "CODEX_SANDBOX"}},
	{"Gemini CLI", []string{"GEMINI_CLI"}},
	{"Cursor", []string{"CURSOR_AGENT"}},
	{"Claude Code", []string{"CLAUDECODE"}},
}

// Name is the agent the environment getenv reads belongs to, or "" when a
// person runs the command themselves. The package reads no environment of its
// own: pass os.Getenv.
func Name(getenv func(string) string) string {
	for _, k := range known {
		for _, v := range k.vars {
			if set(getenv(v)) {
				return k.name
			}
		}
	}
	return title(getenv(Var))
}

// set reports whether a variable says yes.
func set(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "0", "false":
		return false
	}
	return true
}

// title is the program a value of Var names, in words: claude-code_2-1-0
// reads Claude Code. It is "" for a value that names none.
func title(value string) string {
	if !set(value) {
		return ""
	}
	program, _, _ := strings.Cut(strings.TrimSpace(value), "_")
	program, _, _ = strings.Cut(program, "@")
	program, _, _ = strings.Cut(program, "/")
	words := strings.FieldsFunc(program, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for i, w := range words {
		runes := []rune(w)
		runes[0] = unicode.ToUpper(runes[0])
		words[i] = string(runes)
	}
	name := []rune(strings.Join(words, " "))
	if len(name) > maxName || strings.TrimFunc(string(name), unicode.IsDigit) == "" {
		return ""
	}
	return string(name)
}
