package domain

import "errors"

// ErrUnknownItem means a customer asked for an item the shop does not sell.
// Whoever looks up the menu wraps it, so that callers can check it with errors.Is.
var ErrUnknownItem = errors.New("not on the menu")
