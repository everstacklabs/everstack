package contextkeys

import "context"

type consoleClientKey struct{}

// WithConsoleClient carries the request's onboarding client tag across transports.
func WithConsoleClient(ctx context.Context, client string) context.Context {
	return context.WithValue(ctx, consoleClientKey{}, client)
}

func ConsoleClient(ctx context.Context) string {
	client, _ := ctx.Value(consoleClientKey{}).(string)
	return client
}

type onboardingSessionKey struct{}

// WithOnboardingSession records successful cookie-session authentication.
func WithOnboardingSession(ctx context.Context) context.Context {
	return context.WithValue(ctx, onboardingSessionKey{}, true)
}
func OnboardingSession(ctx context.Context) bool {
	authenticated, _ := ctx.Value(onboardingSessionKey{}).(bool)
	return authenticated
}
