package rabbitmq

import (
	"context"
	"errors"
	"fmt"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

// Handler handles the body of one message.
type Handler func(ctx context.Context, body []byte) error

// Consume returns a Session that takes messages from queue one at a time and passes each body to handle:
//   - handle returns nil: Ack, the message is done.
//   - handle fails: Nack without requeue, the message is dropped.
//   - handle fails because ctx is done: no answer at all. The session returns, Run closes the
//     connection, and RabbitMQ puts the message back in the queue for the next consumer.
func Consume(queue, tag string, handle Handler, log logger.Logger) Session {
	return func(ctx context.Context, ch *amqp.Channel) error {
		// One unacknowledged message at a time: finish the current one before taking the next.
		if err := ch.Qos(1, 0, false); err != nil {
			return fmt.Errorf("set qos: %w", err)
		}
		deliveries, err := ch.Consume(queue, tag, false, false, false, false, nil)
		if err != nil {
			return fmt.Errorf("consume %q: %w", queue, err)
		}
		log.Info("waiting for messages", "queue", queue)

		for {
			select {
			case <-ctx.Done():
				return nil
			case d, ok := <-deliveries:
				if !ok {
					return errors.New("deliveries closed")
				}
				log.Info("message received", "queue", queue, "redelivered", d.Redelivered)

				handleErr := handle(ctx, d.Body)
				if handleErr != nil && ctx.Err() != nil {
					log.Warn("stopping: the message goes back to the queue", "error", handleErr)
					return nil
				}
				if err := settle(d, handleErr, log); err != nil {
					return err
				}
			}
		}
	}
}

// settle tells RabbitMQ what became of d, given the error its handler returned.
func settle(d amqp.Delivery, handleErr error, log logger.Logger) error {
	if handleErr == nil {
		if err := d.Ack(false); err != nil {
			return fmt.Errorf("ack: %w", err)
		}
		return nil
	}
	log.Error("drop bad message", "error", handleErr)
	if err := d.Nack(false, false); err != nil {
		return fmt.Errorf("nack: %w", err)
	}
	return nil
}
