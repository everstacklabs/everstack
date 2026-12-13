// Package appservices manages first-party database services independently
// of the sandboxes and app releases that use them.
package appservices

import (
	"context"
	"errors"
	"net"
)

const (
	Postgres = "postgres"
	Redis    = "redis"
)

var ErrVolumeLost = errors.New("database storage identity could not be verified")

// Resource is private to the controller and its driver. It is never a wire
// representation, log field, release setting or client-selected destination.
type Resource struct {
	ID, Tenant, Kind string
	VolumeUID        string `json:"-"`
	Password         string `json:"-"`
}

// Driver methods are idempotent. A false result without an error means the
// requested state is still converging. Suspend must retain storage.
type Driver interface {
	// Prepare allocates storage but must not start a workload. The controller
	// commits the returned UID before calling Ensure on a subsequent pass.
	Prepare(context.Context, Resource) (volumeUID string, err error)
	Ensure(context.Context, Resource) (ready bool, err error)
	Suspend(context.Context, Resource) (stopped bool, err error)
	Delete(context.Context, Resource) (gone bool, err error)
	Dial(context.Context, Resource) (net.Conn, error)
}
