package entryaccess

import (
	"context"
	"time"

	"github.com/jmoiron/sqlx"
)

// Keep the extra column and the flight separate from login decisions. A
// membership can be deleted and recreated for the very same user and role.
type membershipLookup struct{}

// DecideMembership gets a fresh policy answer, including a definitive denial.
// Unlike request admission, it must distinguish a negative Shadow result from
// an unavailable lookup. A flight started before this phase cannot authorize it.
func DecideMembership(ctx context.Context, db *sqlx.DB, userID string, target Target) Decision {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ForRecheck(ctx), defaultEnforceBudget)
	defer cancel()
	ctx = context.WithValue(ctx, membershipLookup{}, true)
	d := Decide(ctx, db, userID, target, "hosting_push")
	return currentMembership(ctx, userID, start, d)
}

func currentMembership(ctx context.Context, userID string, start time.Time, d Decision) Decision {
	if d.Mode == Off || d.Unavailable {
		return d
	}
	unavailable := Decision{Mode: d.Mode, Unavailable: true}
	if p := d.pending; d.Mode == Shadow && !d.Known && p != nil && p.userID == userID {
		select {
		case <-ctx.Done():
			return unavailable
		case <-p.done:
			r := p.value
			if !r.loaded || r.unavailable || !time.Now().Before(r.expires) {
				return unavailable
			}
			d = (outcome{result: r, mode: Shadow, known: true, admit: true}).decision(userID)
		}
	}
	if ctx.Err() != nil || !d.Known || d.readStarted.Before(start) {
		return unavailable
	}
	return d
}
