package entryaccess

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPushMembershipRequiresCurrentPhase(t *testing.T) {
	now := time.Now()
	fresh := result{userID: "approver", organizationID: "org", instanceID: "instance", loaded: true,
		readStarted: now, expires: now.Add(time.Minute)}
	for _, test := range []struct {
		name   string
		change func(*pendingLoad)
		known  bool
	}{
		{"confirmed departure", func(*pendingLoad) {}, true},
		{"joined earlier read", func(p *pendingLoad) { p.value.readStarted = now.Add(-time.Second) }, false},
		{"expired", func(p *pendingLoad) { p.value.expires = now }, false},
		{"outage", func(p *pendingLoad) { p.value.unavailable = true }, false},
		{"other user", func(p *pendingLoad) { p.userID = "other" }, false},
		{"incomplete", func(p *pendingLoad) { p.value.loaded = false }, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := &pendingLoad{userID: fresh.userID, value: fresh, done: make(chan struct{})}
			test.change(p)
			close(p.done)
			d := currentMembership(t.Context(), fresh.userID, now, Decision{Mode: Shadow, Allowed: true, pending: p})
			require.Equal(t, test.known, d.Known)
			require.Equal(t, !test.known, d.Unavailable)
			if test.known {
				require.Equal(t, fresh.userID, d.PlatformUserID)
				require.Empty(t, d.Role)
				require.Empty(t, d.Perms)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	p := &pendingLoad{userID: fresh.userID, done: make(chan struct{})}
	require.True(t, currentMembership(ctx, fresh.userID, now, Decision{Mode: Shadow, pending: p}).Unavailable)
	old := (outcome{result: fresh, mode: Enforce, known: true}).decision(fresh.userID)
	require.True(t, currentMembership(t.Context(), fresh.userID, now.Add(time.Second), old).Unavailable)
}
