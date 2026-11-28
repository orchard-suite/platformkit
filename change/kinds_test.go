package change

import (
	"testing"
	"time"
)

// A gate pack names its estate's kinds beside its rules; the kinds are all
// that is read of it.
const pack = `
pack: acme-gate
version: 1.0.0
status: draft
kinds:
  - name: signs_in
    family: exposure
    means: Who may sign in to a site changes.
    unit: principals
  - name: stops
    family: disruption
    means: It stops or restarts.
    unit: copies
    watch: 1h
params:
  alone: {}
rules:
  - id: effect.signs-in
    kind: effect
    check: effect.size == 0
`

func TestPackKinds(t *testing.T) {
	k, err := PackKinds([]byte(pack))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := k.Get("signs_in"); !ok || got.Family != FamilyExposure || got.Unit != "principals" {
		t.Errorf("the pack's own kind is registered: %+v %v", got, ok)
	}
	if got, _ := k.Get("stops"); got.Watch != Duration(time.Hour) {
		t.Errorf("a base kind takes the pack's watch: %+v", got)
	}
	if _, ok := k.Get("opens"); !ok {
		t.Error("the base kinds stay")
	}
}

func TestPackKindsRefuses(t *testing.T) {
	for name, tc := range map[string]struct{ data, reason string }{
		"unknown field": {"kinds:\n  - {name: sends, family: exposure, means: x, colour: red}\n", ""},
		"bad family":    {"kinds:\n  - {name: sends, family: inert, means: x}\n", "bad_family"},
		"twice":         {"kinds:\n  - {name: sends, family: exposure, means: x}\n  - {name: sends, family: exposure, means: y}\n", "duplicate_kind"},
		"base changed":  {"kinds:\n  - {name: stops, family: exposure, means: x, unit: copies}\n", "base_kind_changed"},
		"not yaml":      {"kinds: [", ""},
	} {
		_, err := PackKinds([]byte(tc.data))
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if tc.reason != "" && Reason(err) != tc.reason {
			t.Errorf("%s: reason %q, want %q (%v)", name, Reason(err), tc.reason, err)
		}
	}
	if k, err := PackKinds([]byte("pack: acme-gate\n")); err != nil || len(k.All()) != len(Base().All()) {
		t.Errorf("a pack with no kinds is the base set: %v", err)
	}
}
