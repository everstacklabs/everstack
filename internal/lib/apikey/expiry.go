package apikey

import (
	"errors"
	"time"
)

// NotExpiredSQL is the predicate every credential lookup adds so that an
// expired key is refused like a revoked one. It reads the database clock,
// so gateways with skewed clocks agree.
const NotExpiredSQL = "(expires_at IS NULL OR expires_at > now())"

// MinExpiryLead is the shortest expiry a new key may be given.
const MinExpiryLead = time.Minute

// ValidateExpiry checks an optional expiry requested for a new key.
func ValidateExpiry(expiresAt *time.Time, now time.Time) error {
	if expiresAt == nil {
		return nil
	}
	if expiresAt.Before(now.Add(MinExpiryLead)) {
		return errors.New("expiry must be at least a minute in the future")
	}
	return nil
}

// CacheUntil is when a cached validity answer must be dropped: after the
// usual TTL, or as the key expires, whichever comes first.
func CacheUntil(now time.Time, ttl time.Duration, keyExpiresAt *time.Time) time.Time {
	until := now.Add(ttl)
	if keyExpiresAt != nil && keyExpiresAt.Before(until) {
		return *keyExpiresAt
	}
	return until
}
