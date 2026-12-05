// Package servicebus takes events from an Azure Service Bus topic
// subscription, for an events.Receiver. Each message's body is one event
// in the structured JSON form, as Event Grid and the suite's senders put
// it there. The member signs in as itself, with its workload identity.
package servicebus

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/messaging/azservicebus"

	"github.com/orchard-suite/platformkit/v3/events"
)

// Config names the subscription.
type Config struct {
	// Namespace is the namespace's name, acme-events, or its host.
	Namespace    string
	Topic        string
	Subscription string
	// Batch is the most messages one Receive takes; 20 when unset.
	Batch int
}

// Source is one topic subscription.
type Source struct {
	client   *azservicebus.Client
	receiver *azservicebus.Receiver
	batch    int
}

// Open signs in with cred, such as azidentity's workload identity
// credential, and opens the subscription in peek-lock mode, so a message
// stays on the broker until the receiver settles it.
func Open(cfg Config, cred azcore.TokenCredential) (*Source, error) {
	if cfg.Namespace == "" || cfg.Topic == "" || cfg.Subscription == "" {
		return nil, errors.New("servicebus: a source needs a namespace, a topic, and a subscription")
	}
	host := cfg.Namespace
	if !strings.Contains(host, ".") {
		host += ".servicebus.windows.net"
	}
	client, err := azservicebus.NewClient(host, cred, nil)
	if err != nil {
		return nil, err
	}
	receiver, err := client.NewReceiverForSubscription(cfg.Topic, cfg.Subscription, &azservicebus.ReceiverOptions{ReceiveMode: azservicebus.ReceiveModePeekLock})
	if err != nil {
		return nil, err
	}
	batch := cfg.Batch
	if batch <= 0 {
		batch = 20
	}
	return &Source{client: client, receiver: receiver, batch: batch}, nil
}

func (s *Source) Receive(ctx context.Context) ([]events.Delivery, error) {
	msgs, err := s.receiver.ReceiveMessages(ctx, s.batch, nil)
	if err != nil {
		return nil, err
	}
	out := make([]events.Delivery, len(msgs))
	for i, m := range msgs {
		out[i] = delivery{r: s.receiver, m: m}
	}
	return out, nil
}

func (s *Source) Close(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return errors.Join(s.receiver.Close(ctx), s.client.Close(ctx))
}

type delivery struct {
	r *azservicebus.Receiver
	m *azservicebus.ReceivedMessage
}

func (d delivery) Body() []byte { return d.m.Body }

func (d delivery) Complete(ctx context.Context) error {
	return d.r.CompleteMessage(ctx, d.m, nil)
}

func (d delivery) Abandon(ctx context.Context) error {
	return d.r.AbandonMessage(ctx, d.m, nil)
}

// Reject moves the message to the subscription's dead-letter queue, with
// the reason it could not be read.
func (d delivery) Reject(ctx context.Context, reason string) error {
	const max = 4096
	if len(reason) > max {
		reason = reason[:max]
	}
	why := "not an event"
	return d.r.DeadLetterMessage(ctx, d.m, &azservicebus.DeadLetterOptions{Reason: &why, ErrorDescription: &reason})
}
