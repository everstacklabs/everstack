package deviceauth

import (
	"context"
	"time"
)

// Login records the resolved platform principal and validity window of
// a verified device login. It contains no reusable bearer credential.
type Login struct {
	UserID, InstanceID, OrganizationID string
	IssuedAt, ExpiresAt                time.Time
}

type verifiedLoginKey struct{}

func WithVerifiedLogin(ctx context.Context, login Login) context.Context {
	return context.WithValue(ctx, verifiedLoginKey{}, login)
}

func VerifiedLogin(ctx context.Context, tenant string) (Login, bool) {
	l, ok := ctx.Value(verifiedLoginKey{}).(Login)
	return l, ok && tenant != "" && l.InstanceID == tenant && l.UserID != "" && l.OrganizationID != "" &&
		!l.IssuedAt.IsZero() && time.Now().Before(l.ExpiresAt)
}
