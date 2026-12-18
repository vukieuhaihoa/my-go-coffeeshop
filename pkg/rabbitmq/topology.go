package rabbitmq

import (
	"fmt"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
)

// Topology describes the exchange, queues and bindings that the shop uses to send and receive events.
type Topology struct {
	Exchange     string
	BaristaQueue string
	KitchenQueue string
	CounterQueue string
}

// NewTopology names the queues after the exchange: the barista queue is "barista."+exchange, the kitchen queue is "kitchen."+exchange, and the counter queue is "counter."+exchange.
func NewTopology(exchange string) Topology {
	return Topology{
		Exchange:     exchange,
		BaristaQueue: "barista." + exchange,
		KitchenQueue: "kitchen." + exchange,
		CounterQueue: "counter." + exchange,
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
		{t.CounterQueue, event.DrinkReadyKey},
		{t.CounterQueue, event.FoodReadyKey},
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
