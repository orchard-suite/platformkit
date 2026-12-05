package events

import (
	"context"
	"encoding/json"
	"sync"
)

// MemorySource is a broker in memory, for a member alone and for tests.
// Abandon puts a message back; Reject sets it aside in Rejected.
type MemorySource struct {
	mu       sync.Mutex
	queue    [][]byte
	ready    chan struct{}
	Rejected []string
}

func NewMemorySource() *MemorySource { return &MemorySource{ready: make(chan struct{}, 1)} }

// Put queues one message body.
func (s *MemorySource) Put(body []byte) {
	s.mu.Lock()
	s.queue = append(s.queue, body)
	s.mu.Unlock()
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

// Send queues one event in the structured JSON form.
func (s *MemorySource) Send(e Event) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	s.Put(b)
	return nil
}

// Waiting counts the messages not yet handed over.
func (s *MemorySource) Waiting() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.queue)
}

func (s *MemorySource) Receive(ctx context.Context) ([]Delivery, error) {
	for {
		s.mu.Lock()
		if len(s.queue) > 0 {
			out := make([]Delivery, len(s.queue))
			for i, b := range s.queue {
				out[i] = &memoryDelivery{s: s, body: b}
			}
			s.queue = nil
			s.mu.Unlock()
			return out, nil
		}
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.ready:
		}
	}
}

func (s *MemorySource) Close(context.Context) error { return nil }

type memoryDelivery struct {
	s    *MemorySource
	body []byte
}

func (d *memoryDelivery) Body() []byte                   { return d.body }
func (d *memoryDelivery) Complete(context.Context) error { return nil }
func (d *memoryDelivery) Abandon(context.Context) error  { d.s.Put(d.body); return nil }
func (d *memoryDelivery) Reject(_ context.Context, reason string) error {
	d.s.mu.Lock()
	defer d.s.mu.Unlock()
	d.s.Rejected = append(d.s.Rejected, reason)
	return nil
}
