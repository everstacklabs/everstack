package alerts

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

// Email targets send Everstack-branded mail to addresses the tenant types in,
// so they are limited to keep a free account from being used as a mail relay.
const (
	cappedMaxEmailTargets    = 1  // email targets per tenant on a capped (Starter) plan
	cappedMaxEmailRecipients = 1  // addresses per email target on a capped plan
	maxEmailRecipients       = 10 // addresses per email target on every other plan
	testEmailsPerDay         = 5  // test sends to email targets per tenant per day
)

var (
	ErrEmailRecipientLimit = errors.New("Starter alerts can email one address. Upgrade to Build to email more people.")
	ErrEmailTargetLimit    = errors.New("Starter includes one email target. Upgrade to Build for more targets.")
	ErrTooManyRecipients   = errors.New("An email target can have at most 10 addresses.")
	ErrTestEmailLimit      = errors.New("Too many test emails today. Try again tomorrow.")
)

// TargetLister lists a tenant's notification targets.
type TargetLister interface {
	ListNotificationTargets(ctx context.Context, tenantID string, targetType *string, limit, offset int32) ([]*NotificationTargetRecord, int32, error)
}

func countRecipients(addresses []string) int {
	n := 0
	for _, a := range addresses {
		if strings.TrimSpace(a) != "" {
			n++
		}
	}
	return n
}

// CheckEmailRecipients limits the addresses on one email target.
func CheckEmailRecipients(ctx context.Context, tenantID string, addresses []string) error {
	n := countRecipients(addresses)
	if n > maxEmailRecipients {
		return ErrTooManyRecipients
	}
	e := entitlement(ctx, tenantID)
	if e.err != nil {
		return e.err
	}
	if e.applies && !e.policy.Unlimited() && n > cappedMaxEmailRecipients {
		return ErrEmailRecipientLimit
	}
	return nil
}

// CheckEmailTargetCapacity is used before creating an email target.
func CheckEmailTargetCapacity(ctx context.Context, store TargetLister, tenantID string) error {
	e := entitlement(ctx, tenantID)
	if e.err != nil {
		return e.err
	}
	if !e.applies || e.policy.Unlimited() {
		return nil
	}
	email := "email"
	_, count, err := store.ListNotificationTargets(ctx, tenantID, &email, 1, 0)
	if err != nil {
		return err
	}
	if int(count) >= cappedMaxEmailTargets {
		return ErrEmailTargetLimit
	}
	return nil
}

// testEmailLimiter counts test sends per tenant on this replica. It is a
// coarse guard against relay abuse, not an exact quota.
type testEmailLimiter struct {
	mu    sync.Mutex
	sends map[string][]time.Time
}

var testEmails = &testEmailLimiter{sends: map[string][]time.Time{}}

// AllowTestEmail records one test send for the tenant, or refuses it.
func AllowTestEmail(tenantID string) error {
	return testEmails.allow(tenantID, time.Now())
}

func (l *testEmailLimiter) allow(tenantID string, now time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-24 * time.Hour)
	kept := l.sends[tenantID][:0]
	for _, t := range l.sends[tenantID] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= testEmailsPerDay {
		l.sends[tenantID] = kept
		return ErrTestEmailLimit
	}
	l.sends[tenantID] = append(kept, now)
	return nil
}

type skipEmailKey struct{}

// WithoutEmail marks a delivery pass that must not send email, such as a
// renotify of an alert whose first email already went out.
func WithoutEmail(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipEmailKey{}, true)
}

func emailSkipped(ctx context.Context) bool {
	v, _ := ctx.Value(skipEmailKey{}).(bool)
	return v
}
