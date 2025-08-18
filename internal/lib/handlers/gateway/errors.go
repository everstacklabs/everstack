package gateway

import "fmt"

// ErrNotImplemented is returned when a provider capability isn't implemented.
type ErrNotImplemented string

func (e ErrNotImplemented) Error() string {
	return fmt.Sprintf("provider capability not implemented: %s", string(e))
}

// RouterError is returned when routing/config selection fails for a request.
type RouterError struct {
	Message string
}

func (e RouterError) Error() string { return e.Message }
