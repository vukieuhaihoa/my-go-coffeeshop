package domain

import "errors"

var (
	// ErrUnknownItem means a customer asked for an item the shop does not sell.
	// Whoever looks up the menu wraps it, so that callers can check it with errors.Is.
	ErrUnknownItem = errors.New("not on the menu")

	// ErrLineItemNotFound means an order has no line item with the given ID.
	ErrLineItemNotFound = errors.New("line item not found")
)
