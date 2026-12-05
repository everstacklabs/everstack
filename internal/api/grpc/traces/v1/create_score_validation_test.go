package v1

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/telemetry/scores"
	tracespb "github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1"
)

// An unknown data_type, or a data_type without its value, is the caller's
// mistake: it must be InvalidArgument (HTTP 400), not the Internal (500) the
// recorder's own validation used to surface as. The recorder has no database
// here, so reaching it would panic: validation must stop the request first.
func TestCreateScoreRejectsInvalidScoresAsInvalidArgument(t *testing.T) {
	srv := CreateServerWithContext(context.Background())
	srv.SetScoreRecorder(scores.NewRecorder(nil))
	v := 0.5
	for name, msg := range map[string]*tracespb.CreateScoreRequest{
		"unknown data type":     {TraceId: "t1", Name: "accuracy", DataType: "PERCENT", NumericValue: &v},
		"empty data type":       {TraceId: "t1", Name: "accuracy", NumericValue: &v},
		"numeric without value": {TraceId: "t1", Name: "accuracy", DataType: "NUMERIC"},
	} {
		_, err := srv.CreateScore(context.Background(), connect.NewRequest(msg))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: want InvalidArgument, got %v", name, err)
		}
	}
}
