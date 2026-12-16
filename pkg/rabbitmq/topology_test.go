package rabbitmq_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/rabbitmq"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/rabbitmq/rabbitmqtest"
)

func TestDeclareKeepsFoodOrdersForTheKitchen(t *testing.T) {
	ch := rabbitmqtest.Channel(t, rabbitmqtest.URL(t))
	topo := rabbitmqtest.Topology(t, ch)

	// A second service declaring the same topology changes nothing.
	if err := topo.Declare(ch); err != nil {
		t.Fatalf("declare again: %v", err)
	}

	// No kitchen has ever run, yet the order waits in its queue instead of being dropped.
	err := ch.PublishWithContext(context.Background(), topo.Exchange, event.KitchenOrderKey, false, false,
		amqp.Publishing{Body: []byte("CROISSANT")})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if d := rabbitmqtest.Receive(t, ch, topo.KitchenQueue); string(d.Body) != "CROISSANT" {
		t.Errorf("kitchen queue gave %q, want %q", d.Body, "CROISSANT")
	}
}

func TestDeclareRefusesAnExchangeOfAnotherKind(t *testing.T) {
	url := rabbitmqtest.URL(t)
	ch := rabbitmqtest.Channel(t, url)

	exchange := fmt.Sprintf("test.fanout.%d", time.Now().UnixNano())
	if err := ch.ExchangeDeclare(exchange, amqp.ExchangeFanout, true, false, false, false, nil); err != nil {
		t.Fatalf("declare fanout exchange: %v", err)
	}
	t.Cleanup(func() { _ = ch.ExchangeDelete(exchange, false, false) })

	// RabbitMQ closes the channel that made the bad declaration, so use another one.
	err := rabbitmq.NewTopology(exchange).Declare(rabbitmqtest.Channel(t, url))
	if err == nil {
		t.Fatal("declare a topic exchange over a fanout one: expected an error, got nil")
	}
	t.Logf("Declare: %v", err)

	var amqpErr *amqp.Error
	if !errors.As(err, &amqpErr) || amqpErr.Code != amqp.PreconditionFailed {
		t.Errorf("error = %v, want AMQP error %d (PRECONDITION_FAILED)", err, amqp.PreconditionFailed)
	}
}

func TestDeclareSendsWhatIsReadyToTheCounter(t *testing.T) {
	ch := rabbitmqtest.Channel(t, rabbitmqtest.URL(t))
	topo := rabbitmqtest.Topology(t, ch)
	// One queue, two bindings: whichever station is done, the counter hears it.
	for _, key := range []string{event.DrinkReadyKey, event.FoodReadyKey} {
		err := ch.PublishWithContext(context.Background(), topo.Exchange, key, false, false,
			amqp.Publishing{Body: []byte(key)})
		if err != nil {
			t.Fatalf("publish %s: %v", key, err)
		}
		if d := rabbitmqtest.Receive(t, ch, topo.CounterQueue); string(d.Body) != key {
			t.Errorf("counter queue gave %q, want %q", d.Body, key)
		}
	}
}
