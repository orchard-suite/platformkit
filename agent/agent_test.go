package agent

import (
	"strings"
	"testing"
)

func TestName(t *testing.T) {
	for _, tc := range []struct {
		what string
		env  map[string]string
		want string
	}{
		{"a person's own shell", nil, ""},
		{"Claude Code", map[string]string{"CLAUDECODE": "1", "AI_AGENT": "claude-code_2-1-0_agent"}, "Claude Code"},
		{"Codex", map[string]string{"CODEX_CI": "1"}, "Codex"},
		{"Codex started by Claude Code", map[string]string{"CLAUDECODE": "1", "CODEX_THREAD_ID": "0199"}, "Codex"},
		{"Gemini CLI", map[string]string{"GEMINI_CLI": "1"}, "Gemini CLI"},
		{"Cursor", map[string]string{"CURSOR_AGENT": "1"}, "Cursor"},
		{"a variable that says no", map[string]string{"CLAUDECODE": "0", "CURSOR_AGENT": "false"}, ""},
		{"an agent this package never heard of", map[string]string{"AI_AGENT": "acme-pilot_1-2"}, "Acme Pilot"},
		{"a program with its version", map[string]string{"AI_AGENT": "goose@1.9.0"}, "Goose"},
		{"a value that names no program", map[string]string{"AI_AGENT": "1"}, ""},
		{"marks alone", map[string]string{"AI_AGENT": "--"}, ""},
		{"a name too long to show", map[string]string{"AI_AGENT": strings.Repeat("a", 61)}, ""},
	} {
		if got := Name(func(k string) string { return tc.env[k] }); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.what, got, tc.want)
		}
	}
}
