package servicebus

import (
	"testing"
	"time"

	"github.com/orchard-suite/platformkit/v3/events"
)

func TestMessageCarriesTheEventWhole(t *testing.T) {
	e, err := events.New("acct-1/2026-10", "tally", "cost.period_closed", "/subscriptions/acct-1", time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC), events.Suite{Actor: "system:tally", Authority: "system:tally", Cause: "invoice"}, map[string]any{"month": "2026-10"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := Message(e)
	if err != nil {
		t.Fatal(err)
	}
	if *m.MessageID != "tally#acct-1/2026-10" || *m.ContentType != events.ContentType || *m.Subject != "cost.period_closed" {
		t.Fatalf("message: id %q type %q subject %q", *m.MessageID, *m.ContentType, *m.Subject)
	}
	back, err := events.Parse(m.Body)
	if err != nil {
		t.Fatal(err)
	}
	if back.Key() != e.Key() || back.Type != e.Type || back.Subject != e.Subject {
		t.Fatalf("parsed back: %+v", back)
	}
}

func TestMessageRefusesAnInvalidEvent(t *testing.T) {
	if _, err := Message(events.Event{}); err == nil {
		t.Fatal("an empty event became a message")
	}
}
