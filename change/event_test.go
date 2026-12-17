package change

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func head(of bool) Header {
	h := Header{Sender: "orrery", Key: "e1", At: time.Now(), Digest: "sha256:" + strings.Repeat("a", 64)}
	if of {
		h.Of = &EventRef{Sender: "orrery", Key: "s1"}
	}
	return h
}

// A stated event carries its statement's own digest, and starts the change.
func TestStatedDigestAndOf(t *testing.T) {
	s := good()
	d, _ := s.Digest()
	e := &Stated{Header: head(false), Statement: s}
	e.Digest = d
	if err := e.Validate(nil); err != nil {
		t.Fatalf("a good stated event is refused: %v", err)
	}
	if e.Event != EventStated {
		t.Errorf("validate fills the event name: %q", e.Event)
	}
	e.Digest = "sha256:" + strings.Repeat("b", 64)
	if Reason(e.Validate(nil)) != "digest_mismatch" {
		t.Error("a stated event's digest is its statement's")
	}
	e.Digest = d
	e.Of = &EventRef{Sender: "orrery", Key: "x"}
	if Reason(e.Validate(nil)) != "bad_of" {
		t.Error("a stated event names no other")
	}
}

// Every later event names the change it belongs to.
func TestLaterEventsNameTheChange(t *testing.T) {
	e := &Decided{Header: head(false), By: Actor{Kind: ActorPerson, ID: "user@example.com"}, Answer: AnswerYes}
	if Reason(e.Validate(nil)) != "missing_of" {
		t.Error("a decided event names its change")
	}
	e.Header = head(true)
	if err := e.Validate(nil); err != nil {
		t.Errorf("a good decided event is refused: %v", err)
	}
	e.Event = EventEnded
	if Reason(e.Validate(nil)) != "event_mismatch" {
		t.Error("an event's name is its type's")
	}
}

// The fences hold in the event itself: a fence never routes to no one, and
// a route with no judge is to people by the judge_down fence.
func TestFences(t *testing.T) {
	zero := 0
	people := Route{To: RoutePeople, Grants: []Grant{{Values: []string{"admins"}}}, Quorum: 1}
	judge := &Judge{Name: "trellis", Version: "1", Pack: "gate"}
	cases := []struct {
		reason string
		e      Routed
	}{
		{"fence_ignored", Routed{Header: head(true), Judge: judge, Route: Route{To: RouteNoOne}, Reasons: []RouteReason{{Part: &zero, Fence: FenceUnknown}}}},
		{"missing_judge", Routed{Header: head(true), Route: Route{To: RouteNoOne}, Reasons: []RouteReason{{Effect: &zero}}}},
		{"missing_judge", Routed{Header: head(true), Route: people, Reasons: []RouteReason{{Effect: &zero}}}},
		{"bad_quorum", Routed{Header: head(true), Judge: judge, Route: Route{To: RoutePeople, Grants: people.Grants}}},
		{"empty_reason", Routed{Header: head(true), Judge: judge, Route: people, Reasons: []RouteReason{{Proof: ProofClaimed}}}},
		{"email_in_name", Routed{Header: head(true), Judge: judge, Route: people, Reasons: []RouteReason{{Effect: &zero, Rule: "ask user@example.com"}}}},
		{"email_in_name", Routed{Header: head(true), Judge: judge, Route: people, Reasons: []RouteReason{{Rule: "grants", Says: "user@example.com gains access"}}}},
		{"value_in_name", Routed{Header: head(true), Judge: judge, Route: Route{To: RouteNoOne}, Reasons: []RouteReason{{Rule: "tags-only", Says: "sets env=prod"}}}},
	}
	for _, c := range cases {
		if got := Reason(c.e.Validate(nil)); got != c.reason {
			t.Errorf("want %s, got %q", c.reason, got)
		}
	}
	down := Routed{Header: head(true), Route: people, Reasons: []RouteReason{{Fence: FenceJudgeDown}}}
	if err := down.Validate(nil); err != nil {
		t.Errorf("a judge-down route to people is refused: %v", err)
	}
}

// A statement that differed is refused, and says how.
func TestEndedCheck(t *testing.T) {
	e := &Ended{Header: head(true), Outcome: OutcomeRefused, Check: CheckDiffered}
	if Reason(e.Validate(nil)) != "missing_differs" {
		t.Error("a statement that differed names what differed")
	}
	e.Differs = []string{"summary"}
	if Reason(e.Validate(nil)) != "bad_differs" {
		t.Error("differs names statement fields only")
	}
	e.Differs = []string{"effects"}
	e.Outcome = OutcomeOK
	if Reason(e.Validate(nil)) != "ran_differed" {
		t.Error("a statement that differed never runs")
	}
}

// Blind is its own verdict, and the kinds it names are registered.
func TestObserved(t *testing.T) {
	now := time.Now()
	e := &Observed{Header: head(true), Watch: Watcher{Name: "dispatch", Version: "1"}, From: now, To: now.Add(time.Minute),
		Sights: []Sight{{Kind: "stops", Subject: Ref{Blueprint: "workload", Key: "a"}, Path: PathInPlace, Verdict: VerdictBlind}}}
	if err := e.Validate(nil); err != nil {
		t.Fatalf("a good observation is refused: %v", err)
	}
	e.Sights[0].Kind = "halts"
	if Reason(e.Validate(nil)) != "unknown_kind" {
		t.Error("a sight's kind is registered")
	}
	e.Sights[0].Kind = "stops"
	e.To = now.Add(-time.Minute)
	if Reason(e.Validate(nil)) != "bad_window" {
		t.Error("a window never ends before it starts")
	}
}

// Decode gives back the event's own type, and refuses a field the
// contract does not have.
func TestDecode(t *testing.T) {
	e := &Decided{Header: head(true), By: Actor{Kind: ActorAgent, ID: "a"}, Answer: AnswerNo}
	if err := e.Validate(nil); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(e)
	got, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if d, ok := got.(*Decided); !ok || d.Answer != AnswerNo || d.Head().Of.Key != "s1" {
		t.Errorf("decode: %#v", got)
	}
	bad := strings.Replace(string(b), `"answer"`, `"note":"x","answer"`, 1)
	if _, err := Decode([]byte(bad)); err == nil {
		t.Error("an extra field is refused")
	}
	if _, err := Decode([]byte(`{"event":"change.guessed"}`)); Reason(err) != "unknown_event" {
		t.Errorf("an unknown event: %v", err)
	}
}

// A base kind keeps its family and unit; an estate may change its watch.
func TestBaseKindsHold(t *testing.T) {
	k := Base()
	if err := k.Add(Kind{Name: "stops", Family: FamilyExposure, Means: "x", Unit: "copies"}); Reason(err) != "base_kind_changed" {
		t.Errorf("a base kind's family is the suite's: %v", err)
	}
	if err := k.Add(Kind{Name: "stops", Family: FamilyDisruption, Means: "x", Unit: "copies", Watch: Duration(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if got, _ := k.Get("stops"); got.Watch != Duration(time.Hour) || got.Means != "It stops or restarts." {
		t.Errorf("only the watch changes: %+v", got)
	}
	if n := len(Base().All()); n != 6 {
		t.Errorf("the base set is six kinds, got %d", n)
	}
	if got, _ := Base().Get("stops"); got.Watch != Duration(30*time.Minute) {
		t.Error("Base is a fresh registry each time")
	}
	if _, err := LoadKinds(strings.NewReader(`{"kinds":[{"name":"sends","family":"exposure","means":"x"},{"name":"sends","family":"exposure","means":"y"}]}`)); Reason(err) != "duplicate_kind" {
		t.Errorf("a file names a kind once: %v", err)
	}
}

// A sight says the path the change took, so proof counts by it.
func TestSightPath(t *testing.T) {
	now := time.Now()
	e := &Observed{Header: head(true), Watch: Watcher{Name: "dispatch", Version: "1"}, From: now, To: now,
		Sights: []Sight{{Kind: "stops", Subject: Ref{Blueprint: "workload", Key: "a"}, Verdict: VerdictClean}}}
	if Reason(e.Validate(nil)) != "missing_path" {
		t.Error("a sight names its path")
	}
}

// A judge checks its answer on its own, before any event carries it.
func TestValidateRouteOnItsOwn(t *testing.T) {
	people := Route{To: RoutePeople, Grants: []Grant{{Field: "team", Values: []string{"platform"}}}, Quorum: 1}
	if err := ValidateRoute("route", people, []RouteReason{{Fence: FenceAsker}}); err != nil {
		t.Fatalf("a route to people is refused: %v", err)
	}
	if Reason(ValidateRoute("route", Route{To: RoutePeople, Quorum: 1}, nil)) != "missing_grants" {
		t.Error("a route to people names who may decide")
	}
	if Reason(ValidateRoute("route", Route{To: RouteNoOne, Quorum: 1}, nil)) != "bad_route" {
		t.Error("a route of no one names no quorum")
	}
	if Reason(ValidateRoute("route", Route{To: RouteNoOne}, []RouteReason{{Fence: FenceUnknown}})) != "fence_ignored" {
		t.Error("a fence never sends a change to no one")
	}
	if Reason(Draft{Route: people}.Validate("drafts[0]")) != "missing_pack" {
		t.Error("a draft names its pack")
	}
	if err := (Judge{Name: "trellis", Version: "6.2.0", Pack: "acme-gate@1.0.0"}).Validate(); err != nil {
		t.Fatalf("a judge is refused: %v", err)
	}
	if Reason((Judge{Name: "Trellis", Version: "6.2.0", Pack: "gate"}).Validate()) != "bad_slug" {
		t.Error("a judge's name is a slug")
	}
}

func written() *Written {
	h := head(false)
	h.Digest = ""
	return &Written{
		Header:    h,
		Log:       Log{Kind: "azure-activity", Name: "cloud-activity", Ref: "r1"},
		Actor:     Actor{Kind: ActorPerson, ID: "user@example.com"},
		Resource:  "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/acme/providers/Microsoft.Web/sites/acme-api",
		Operation: "Microsoft.Web/sites/config/write",
	}
}

// A write no gated change made is a change of its own: no change, no
// digest. One a change made names it, with its digest and the thing.
func TestWrittenStatedOrNot(t *testing.T) {
	w := written()
	if err := w.Validate(nil); err != nil || !w.Unstated() {
		t.Fatalf("an unstated write is refused or not unstated: %v", err)
	}
	w.Digest = "sha256:" + strings.Repeat("a", 64)
	if Reason(w.Validate(nil)) != "bad_digest" {
		t.Error("an unstated write has no digest")
	}
	w.Of = &EventRef{Sender: "orrery", Key: "s1"}
	if Reason(w.Validate(nil)) != "missing_thing" {
		t.Error("a matched write names the thing its change touched")
	}
	w.Thing = &Ref{Blueprint: "azure_resource", Key: "acme-api"}
	if err := w.Validate(nil); err != nil || w.Unstated() {
		t.Errorf("a matched write is refused or unstated: %v", err)
	}
	w.Of.Event = EventWritten
	if Reason(w.Validate(nil)) != "bad_of" {
		t.Error("a write names a change.stated event, never another write")
	}
}

// The watch's verdict on an unstated change names its write and no digest;
// no other event may name a write.
func TestObservedOfWritten(t *testing.T) {
	h := head(true)
	h.Of.Event = EventWritten
	h.Digest = ""
	o := &Observed{Header: h, Watch: Watcher{Name: "dispatch", Version: "1"}, From: time.Now(), To: time.Now()}
	if err := o.Validate(nil); err != nil {
		t.Fatalf("a verdict on an unstated change is refused: %v", err)
	}
	o.Digest = "sha256:" + strings.Repeat("a", 64)
	if Reason(o.Validate(nil)) != "bad_digest" {
		t.Error("a change nobody stated has no digest")
	}
	e := &Ended{Header: h, Outcome: OutcomeOK, Check: CheckMatched}
	if Reason(e.Validate(nil)) != "bad_of" {
		t.Error("only the watch's verdict names a write")
	}
}

// Decode reads a write, and the other events still refuse a missing digest.
func TestDecodeWritten(t *testing.T) {
	w := written()
	w.Event = EventWritten
	b, _ := json.Marshal(w)
	ev, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ev.(*Written); !ok || ev.Validate(nil) != nil {
		t.Errorf("decoded %T, valid %v", ev, ev.Validate(nil))
	}
	d := &Decided{Header: head(true), By: Actor{Kind: ActorPerson, ID: "user@example.com"}, Answer: AnswerYes}
	d.Digest = ""
	if Reason(d.Validate(nil)) != "bad_digest" {
		t.Error("a later event of a stated change carries its digest")
	}
}
