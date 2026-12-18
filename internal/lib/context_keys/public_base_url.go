package contextkeys

import "context"

type publicBaseURLKey struct{}

// WithRequestBaseURL records the external scheme and host for generated links.
// This is display information only, never tenant or authentication evidence.
func WithRequestBaseURL(ctx context.Context, base string) context.Context {
	return context.WithValue(ctx, publicBaseURLKey{}, base)
}

func RequestBaseURL(ctx context.Context) string {
	base, _ := ctx.Value(publicBaseURLKey{}).(string)
	return base
}
