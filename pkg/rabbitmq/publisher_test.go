package rabbitmq_test

import (
	"context"
	"testing"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/rabbitmq"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/rabbitmq/rabbitmqtest"
)

func TestPublishWithIDSendsTheID(t *testing.T) {
	rabbitURL := rabbitmqtest.URL(t)
	ch := rabbitmqtest.Channel(t, rabbitURL)
	topo := rabbitmqtest.Topology(t, ch)

	pub := rabbitmq.NewPublisher(topo.Exchange)
	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- rabbitmq.Run(ctx, rabbitURL, topo, pub.Session) }()
	t.Cleanup(func() {
		cancel()
		if err := <-runErr; err != nil {
			t.Errorf("Run = %v, want nil once ctx is done", err)
		}
	})
	waitFor(t, pub.Ready(), "a channel for the publisher")

	const id = "01a2b3c4-0000-7000-8000-000000000001"
	if err := pub.PublishWithID(context.Background(), id, event.BaristaOrderKey, []byte("LATTE")); err != nil {
		t.Fatalf("PublishWithID: %v", err)
	}

	d := rabbitmqtest.Receive(t, ch, topo.BaristaQueue)
	if d.MessageId != id {
		t.Errorf("MessageId = %q, want %q", d.MessageId, id)
	}
	if string(d.Body) != "LATTE" {
		t.Errorf("body = %q, want %q", d.Body, "LATTE")
	}
}
