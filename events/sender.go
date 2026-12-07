package events

import (
	"context"
	"encoding/json"
)

// Sender puts one event on the estate's broker. A member never calls it in
// the path of a change: it saves the event with the change and a worker
// hands each saved event to a Sender until the broker takes it (decision
// 1004). Send returns only once the broker holds the event.
type Sender interface {
	Send(ctx context.Context, e Event) error
}

// MemorySender keeps what it was sent, for a member alone and for tests.
// Into, when set, is the in-memory broker the events go to.
type MemorySender struct {
	Into *MemorySource
	Sent []Event
}

func (s *MemorySender) Send(_ context.Context, e Event) error {
	if err := e.Validate(); err != nil {
		return err
	}
	if _, err := json.Marshal(e); err != nil {
		return err
	}
	s.Sent = append(s.Sent, e)
	if s.Into != nil {
		return s.Into.Send(e)
	}
	return nil
}
