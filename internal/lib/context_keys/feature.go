package contextkeys

import "context"

type featureKey struct{}

// WithFeature labels an ordinary billable provider call for trace attribution.
// It deliberately does not change internal-call or billing semantics.
func WithFeature(ctx context.Context, feature string) context.Context {
	return context.WithValue(ctx, featureKey{}, feature)
}

func Feature(ctx context.Context) string {
	feature, _ := ctx.Value(featureKey{}).(string)
	return feature
}
