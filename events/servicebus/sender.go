package servicebus

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/messaging/azservicebus"

	"github.com/orchard-suite/platformkit/v3/events"
)

// Target names the topic a Sender puts events on.
type Target struct {
	// Namespace is the namespace's name, acme-events, or its host.
	Namespace string
	Topic     string
}

// Sender puts events on one Service Bus topic, each in the structured
// JSON form a Source reads. The message's id is the event's key, so a
// topic with duplicate detection on keeps an event sent twice once.
type Sender struct {
	client *azservicebus.Client
	sender *azservicebus.Sender
}

// OpenSender signs in with cred, as Open does, and opens the topic.
func OpenSender(t Target, cred azcore.TokenCredential) (*Sender, error) {
	if t.Namespace == "" || t.Topic == "" {
		return nil, errors.New("servicebus: a sender needs a namespace and a topic")
	}
	host := t.Namespace
	if !strings.Contains(host, ".") {
		host += ".servicebus.windows.net"
	}
	client, err := azservicebus.NewClient(host, cred, nil)
	if err != nil {
		return nil, err
	}
	sender, err := client.NewSender(t.Topic, nil)
	if err != nil {
		return nil, err
	}
	return &Sender{client: client, sender: sender}, nil
}

// Message is the Service Bus message an event travels as.
func Message(e events.Event) (*azservicebus.Message, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	body, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}
	id := e.Key().String()
	if len(id) > 128 {
		id = id[:128]
	}
	ct := events.ContentType
	subject := e.Type
	return &azservicebus.Message{
		MessageID:   &id,
		ContentType: &ct,
		Subject:     &subject,
		Body:        body,
		ApplicationProperties: map[string]any{
			"cloudEvents:type":    e.Type,
			"cloudEvents:source":  e.Source,
			"cloudEvents:subject": e.Subject,
		},
	}, nil
}

func (s *Sender) Send(ctx context.Context, e events.Event) error {
	m, err := Message(e)
	if err != nil {
		return err
	}
	return s.sender.SendMessage(ctx, m, nil)
}

func (s *Sender) Close(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return errors.Join(s.sender.Close(ctx), s.client.Close(ctx))
}
