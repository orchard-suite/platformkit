package events

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var at = time.Date(2026, 12, 5, 18, 30, 0, 0, time.UTC)

func TestNewCarriesTheSuiteTwice(t *testing.T) {
	e, err := New("ev-1", "https://hub.example.com/orgs/acme", "acme.item.moved", "ACME-7", at,
		Suite{Actor: "person:p1", Authority: "person:p1", Cause: "write:42", Effects: []string{"ACME-7", "ACME-8"}},
		map[string]any{"state": "done"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(e)
	var m map[string]any
	json.Unmarshal(b, &m)
	if m["specversion"] != "1.0" || m["effects"] != "ACME-7 ACME-8" || m["actor"] != "person:p1" || m["time"] != "2026-12-05T18:30:00Z" {
		t.Fatalf("the envelope: %s", b)
	}
	data := m["data"].(map[string]any)
	if data["state"] != "done" || data["suite"].(map[string]any)["cause"] != "write:42" {
		t.Fatalf("the data: %v", data)
	}
	back, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	s, ok := back.Suite()
	if !ok || s.Actor != "person:p1" || len(s.Effects) != 2 || back.Key() != (Key{Source: "https://hub.example.com/orgs/acme", ID: "ev-1"}) || !back.Time.Equal(at) {
		t.Fatalf("read back: %+v %+v", back, s)
	}
}

func TestNewRefusesDataThatIsNotAnObject(t *testing.T) {
	if _, err := New("ev-1", "s", "t", "", at, Suite{}, []string{"a"}); err == nil {
		t.Fatal("a list as data was taken")
	}
}

// An event the hub's TypeScript envelope writes reads here unchanged.
func TestParseReadsTheHubsEnvelope(t *testing.T) {
	raw := `{"specversion":"1.0","id":"01HX","source":"https://hub.example.com/orgs/acme","type":"acme.item.moved","subject":"ACME-7",
	"time":"2026-12-05T18:30:00.123Z","datacontenttype":"application/json","actor":"agent:a1","authority":"delegation:3","cause":"proof","effects":"ACME-7",
	"data":{"state":"done","suite":{"actor":"agent:a1","authority":"delegation:3","cause":"proof","effects":["ACME-7"]}}}`
	e, err := Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if e.Extension(ExtAuthority) != "delegation:3" || e.Subject != "ACME-7" {
		t.Fatalf("%+v", e)
	}
	if s, ok := e.Suite(); !ok || s.Authority != "delegation:3" {
		t.Fatalf("suite %+v", s)
	}
}

// A cloud's own change event carries no suite fields and reads the same way.
func TestParseReadsACloudsChangeEvent(t *testing.T) {
	raw := `{"specversion":"1.0","id":"6f1c0d5e-0000-4000-8000-000000000001",
	"source":"/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/acme/providers/Microsoft.KeyVault/vaults/acme-vault",
	"type":"Microsoft.KeyVault.SecretNewVersionCreated","subject":"acme-token","time":"2026-12-05T18:30:00.1234567Z",
	"data":{"Id":"https://acme-vault.vault.azure.net/secrets/acme-token/abc","VaultName":"acme-vault","ObjectType":"Secret","ObjectName":"acme-token","Version":"abc"}}`
	e, err := Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := e.Suite(); ok {
		t.Fatal("a cloud's event read as carrying suite fields")
	}
	var d struct{ ObjectName, Version string }
	if err := e.Decode(&d); err != nil || d.ObjectName != "acme-token" || d.Version != "abc" {
		t.Fatalf("%v %+v", err, d)
	}
	if len(e.Extensions) != 0 {
		t.Fatalf("extensions %v", e.Extensions)
	}
}

func TestParseRefusesWhatIsNotAnEvent(t *testing.T) {
	cases := map[string]string{
		"version":    `{"specversion":"0.3","id":"1","source":"s","type":"t"}`,
		"no id":      `{"specversion":"1.0","source":"s","type":"t"}`,
		"base64":     `{"specversion":"1.0","id":"1","source":"s","type":"t","data_base64":"AA=="}`,
		"not json":   `{"specversion":"1.0","id":"1","source":"s","type":"t","datacontenttype":"text/plain","data":"x"}`,
		"bad name":   `{"specversion":"1.0","id":"1","source":"s","type":"t","Actor":"x"}`,
		"object ext": `{"specversion":"1.0","id":"1","source":"s","type":"t","actor":{"a":1}}`,
		"float ext":  `{"specversion":"1.0","id":"1","source":"s","type":"t","n":1.5}`,
		"bad time":   `{"specversion":"1.0","id":"1","source":"s","type":"t","time":"yesterday"}`,
		"long id":    `{"specversion":"1.0","id":"` + strings.Repeat("x", MaxID+1) + `","source":"s","type":"t"}`,
		"not an obj": `[1]`,
	}
	for name, raw := range cases {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

func TestIntegerExtensionsKeepTheirType(t *testing.T) {
	e, err := Parse([]byte(`{"specversion":"1.0","id":"1","source":"s","type":"t","attempt":3,"urgent":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if e.Extensions["attempt"] != int64(3) || e.Extensions["urgent"] != true || e.Extension("attempt") != "3" {
		t.Fatalf("%#v", e.Extensions)
	}
	b, _ := json.Marshal(e)
	if !strings.Contains(string(b), `"attempt":3`) {
		t.Fatalf("%s", b)
	}
}

func TestMemorySenderPutsEventsOnTheMemoryBroker(t *testing.T) {
	into := NewMemorySource()
	s := &MemorySender{Into: into}
	e, err := New("k1", "tally", "cost.period_closed", "acct", time.Now(), Suite{Actor: "system:tally"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	if len(s.Sent) != 1 || into.Waiting() != 1 {
		t.Fatalf("sent %d, waiting %d", len(s.Sent), into.Waiting())
	}
}
