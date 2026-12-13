package inferenceusage

import (
	"context"

	"github.com/everstacklabs/everstack/internal/billingmeter"
)

type scopeKey struct{}

// Scope collects actual attempt settlements, including internal work, for
// an enclosing operation. A child keeps its own history and contributes
// its evidence to the parent even on failure. Both paths use stable IDs.
func Scope(ctx context.Context, recorder *Recorder) (context.Context, func()) {
	parent := ScopedRecorder(ctx)
	ctx = context.WithValue(ctx, scopeKey{}, recorder)
	ctx = billingmeter.WithSettleObserver(ctx, func(u billingmeter.SettledUsage) { recorder.Add(FromSettlement(u)) })
	return ctx, func() {
		if parent != nil && parent != recorder {
			parent.Add(recorder.Calls()...)
		}
	}
}

// ScopedRecorder is nil outside an operation that requests a receipt.
func ScopedRecorder(ctx context.Context) *Recorder {
	r, _ := ctx.Value(scopeKey{}).(*Recorder)
	return r
}
