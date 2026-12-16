package appservices

import (
	"context"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func tunnel(l *clientLimits, tenant, id string) (func(), error) {
	return l.reserve(tenant, id, maxTunnels, maxTenantTunnels, maxServiceTunnels)
}

func TestTunnelsCannotLockOutOtherTenants(t *testing.T) {
	var m Manager
	var held []func()
	// Every database in a full pool of 16, four per tenant, at its limit.
	for tenant := range 4 {
		for db := range 4 {
			for {
				release, err := tunnel(&m.tunnels, fmt.Sprint("busy-", tenant), fmt.Sprint(tenant, "-", db))
				if err != nil {
					require.ErrorIs(t, err, ErrBusy)
					break
				}
				held = append(held, release)
			}
		}
	}
	require.Len(t, held, 4*maxTenantTunnels)
	release, err := tunnel(&m.tunnels, "quiet", "mine")
	require.NoError(t, err)
	release()

	// A tenant at its own tunnel limit can still look at its data.
	release, err = m.previews.reserve("busy-0", "0-0", maxPreviews, maxTenantPreviews, maxServicePreviews)
	require.NoError(t, err)
	release()

	for _, free := range held {
		free()
		free() // Releasing twice must not free somebody else's slot.
	}
	require.Zero(t, m.tunnels.total)
	require.Empty(t, m.tunnels.tenants)
	require.Empty(t, m.tunnels.clients)
}

// A busy database must look the same to another tenant as one that does
// not exist. The lookup after this step answers "not found" for both.
func TestLimitDoesNotRevealAnotherTenantsDatabase(t *testing.T) {
	var l clientLimits
	for range maxServiceTunnels {
		_, err := tunnel(&l, "owner", "db")
		require.NoError(t, err)
	}
	_, err := tunnel(&l, "owner", "db")
	require.ErrorIs(t, err, ErrBusy)
	_, err = tunnel(&l, "stranger", "db")
	require.NoError(t, err)
}

func TestIdleTunnelEnds(t *testing.T) {
	for _, direction := range []string{"read", "write"} {
		t.Run(direction, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			near, far := net.Pipe()
			defer near.Close()
			defer far.Close()
			const idle = 400 * time.Millisecond
			timer := time.AfterFunc(idle, cancel)
			defer timer.Stop()
			conn := idleConn{near, timer, idle}
			go func() {
				if direction == "read" {
					_, _ = io.Copy(io.Discard, conn)
				} else {
					_, _ = io.Copy(io.Discard, far)
				}
			}()
			// One-way traffic for longer than the limit keeps it open.
			for range 8 {
				var err error
				if direction == "read" {
					_, err = far.Write([]byte("x"))
				} else {
					_, err = conn.Write([]byte("x"))
				}
				require.NoError(t, err)
				time.Sleep(idle / 5)
				require.NoError(t, ctx.Err())
			}
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("silent tunnel stayed open")
			}
		})
	}
}
