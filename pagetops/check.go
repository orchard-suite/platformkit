package pagetops

import "testing"

// Check runs c inside a Go test, for a member whose pages a test serves.
func Check(t testing.TB, c Config) {
	t.Helper()
	found, err := Run(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	said, ok := Say(found)
	if !ok && !c.Write {
		t.Fatal("\n" + said)
	}
	t.Log(said)
}

// MustNames is Names inside a Go test.
func MustNames(t testing.TB, file, pattern string) []string {
	t.Helper()
	names, err := Names(file, pattern)
	if err != nil {
		t.Fatal(err)
	}
	return names
}
