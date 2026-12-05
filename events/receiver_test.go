package events

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

type thing struct{ version int }

// setup is a receiver on a memory source whose handler reads a thing again
// from its source and records what it acted on.
func setup(t *testing.T, store Store) (*Receiver, *MemorySource, *map[string]int, *int, *error) {
	t.Helper()
	src := NewMemorySource()
	source := map[string]int{"acme-token": 2}
	acted := map[string]int{}
	reads := 0
	var readErr error
	r, err := NewReceiver(Config{Service: "acme", Source: src, Store: store, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return at }})
	if err != nil {
		t.Fatal(err)
	}
	r.Handle("Microsoft.KeyVault.*", Reread(
		func(_ context.Context, e Event) (thing, error) {
			reads++
			if readErr != nil {
				return thing{}, readErr
			}
			return thing{version: source[e.Subject]}, nil
		},
		func(_ context.Context, e Event, now thing) error {
			acted[e.Subject] = now.version
			return nil
		}))
	return r, src, &acted, &reads, &readErr
}

func vaultEvent(id string) Event {
	return Event{ID: id, Source: "/vaults/acme-vault", Type: "Microsoft.KeyVault.SecretNewVersionCreated", Subject: "acme-token", Data: []byte(`{"Version":"1"}`)}
}

func deliverAll(t *testing.T, r *Receiver, src *MemorySource) []string {
	t.Helper()
	var out []string
	for src.Waiting() > 0 {
		batch, err := src.Receive(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range batch {
			out = append(out, r.Deliver(context.Background(), d))
		}
	}
	return out
}

// The handler acts on what it read from the source, not on the event's
// text, and a second delivery of the same event does nothing.
func TestAnEventIsActedOnOnceFromWhatTheSourceSays(t *testing.T) {
	r, src, acted, reads, _ := setup(t, NewMemoryStore())
	src.Send(vaultEvent("e1"))
	src.Send(vaultEvent("e1"))
	got := deliverAll(t, r, src)
	if len(got) != 2 || got[0] != OutcomeActed || got[1] != OutcomeDuplicate {
		t.Fatalf("outcomes %v", got)
	}
	if (*acted)["acme-token"] != 2 || *reads != 1 {
		t.Fatalf("acted %v after %d reads", *acted, *reads)
	}
}

// A read that fails hands the event back, and it is acted on once the
// source answers.
func TestAFailedReadHandsTheEventBack(t *testing.T) {
	r, src, acted, _, readErr := setup(t, NewMemoryStore())
	*readErr = errors.New("vault unreachable")
	src.Send(vaultEvent("e1"))
	batch, _ := src.Receive(context.Background())
	if got := r.Deliver(context.Background(), batch[0]); got != OutcomeFailed || src.Waiting() != 1 {
		t.Fatalf("%s, %d waiting", got, src.Waiting())
	}
	*readErr = nil
	if got := deliverAll(t, r, src); len(got) != 1 || got[0] != OutcomeActed || (*acted)["acme-token"] != 2 {
		t.Fatalf("%v %v", got, *acted)
	}
}

func TestWhatIsNotAnEventIsSetAside(t *testing.T) {
	r, src, _, _, _ := setup(t, NewMemoryStore())
	src.Put([]byte(`{"hello":"world"}`))
	if got := deliverAll(t, r, src); got[0] != OutcomeRejected || len(src.Rejected) != 1 {
		t.Fatalf("%v %v", got, src.Rejected)
	}
}

func TestAnEventWithNoHandlerIsLetGo(t *testing.T) {
	r, src, _, reads, _ := setup(t, NewMemoryStore())
	src.Send(Event{ID: "e2", Source: "s", Type: "Microsoft.Resources.ResourceWriteSuccess"})
	if got := deliverAll(t, r, src); got[0] != OutcomeIgnored || *reads != 0 {
		t.Fatalf("%v", got)
	}
}

func TestRunStopsWithItsContext(t *testing.T) {
	src := NewMemorySource()
	r, err := NewReceiver(Config{Service: "acme", Source: src, Store: NewMemoryStore(), Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	acted := make(chan string, 1)
	r.Handle("Microsoft.KeyVault.SecretNewVersionCreated", Reread(
		func(context.Context, Event) (int, error) { return 2, nil },
		func(_ context.Context, e Event, _ int) error { acted <- e.Subject; return nil }))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- r.Run(ctx) }()
	src.Send(vaultEvent("e1"))
	select {
	case <-acted:
	case <-time.After(5 * time.Second):
		t.Fatal("never acted")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestTheSQLStoreKeepsAKeyOnce(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx := context.Background()
	s, err := NewSQLStore(ctx, db, SQLite, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewSQLStore(ctx, db, SQLite, ""); err != nil {
		t.Fatalf("a second open: %v", err)
	}
	k := Key{Source: "s", ID: "1"}
	for range 2 {
		if err := s.Keep(ctx, k, at); err != nil {
			t.Fatal(err)
		}
	}
	if seen, err := s.Seen(ctx, k); err != nil || !seen {
		t.Fatalf("%v %v", seen, err)
	}
	if err := s.Forget(ctx, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if seen, _ := s.Seen(ctx, k); seen {
		t.Fatal("a forgotten key is still seen")
	}
	r, src, _, reads, _ := setup(t, s)
	src.Send(vaultEvent("e1"))
	src.Send(vaultEvent("e1"))
	if got := deliverAll(t, r, src); got[1] != OutcomeDuplicate || *reads != 1 {
		t.Fatalf("%v", got)
	}
}

func TestPostgresPlaceholdersAreNumbered(t *testing.T) {
	s := &SQLStore{dialect: Postgres}
	if got := s.q("a = ? and b = ?"); got != "a = $1 and b = $2" {
		t.Fatal(got)
	}
	if _, err := NewSQLStore(context.Background(), nil, Postgres, "Bad-Name"); err == nil {
		t.Fatal("a bad table name was taken")
	}
}
