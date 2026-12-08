package rabbitmq

import (
	"fmt"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
)

// Topology names the exchange that carries the orders, and the queue each station reads from.
// Every service declares the whole topology each time it connects: it does not matter which
// service starts first, and no order is dropped because its station has never run.
type Topology struct {
	Exchange     string
	BaristaQueue string
	KitchenQueue string
}

// NewTopology names the queues after the exchange: "orders" gives "barista.orders" and "kitchen.orders".
func NewTopology(exchange string) Topology {
	return Topology{
		Exchange:     exchange,
		BaristaQueue: "barista." + exchange,
		KitchenQueue: "kitchen." + exchange,
	}
}

// Declare creates the exchange, the queues and their bindings, or checks that they already exist
// with the same settings. If one exists with other settings, RabbitMQ refuses with error 406
// (PRECONDITION_FAILED) and closes ch.
func (t Topology) Declare(ch *amqp.Channel) error {
	if err := ch.ExchangeDeclare(t.Exchange, amqp.ExchangeTopic, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare exchange %q: %w", t.Exchange, err)
	}

	bindings := []struct{ queue, key string }{
		{t.BaristaQueue, event.BaristaOrderKey},
		{t.KitchenQueue, event.KitchenOrderKey},
	}
	for _, b := range bindings {
		if _, err := ch.QueueDeclare(b.queue, true, false, false, false, nil); err != nil {
			return fmt.Errorf("declare queue %q: %w", b.queue, err)
		}

		if err := ch.QueueBind(b.queue, b.key, t.Exchange, false, nil); err != nil {
			return fmt.Errorf("bind queue %q to %q: %w", b.queue, b.key, err)
		}
	}
	return nil
}
