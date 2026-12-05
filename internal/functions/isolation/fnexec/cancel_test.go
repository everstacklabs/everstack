package fnexec

import (
	"context"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/functions/isolation"
)

// cancellingExecer cancels the call's context while the function runs, the
// way a caller disconnecting or a gateway shutdown does, and then reports what
// sandbox backends report for any interrupted exec.
type cancellingExecer struct {
	*scriptExecer
	cancel  context.CancelFunc
	failRun bool
}

func (e *cancellingExecer) Exec(ctx context.Context, cmd ExecCall) (*ExecOutcome, error) {
	if strings.Contains(strings.Join(cmd.Command, " "), "wrapper.") {
		e.cancel()
		if e.failRun {
			return nil, context.Canceled
		}
		return &ExecOutcome{ExitCode: -1, TimedOut: true}, nil
	}
	return e.scriptExecer.Exec(ctx, cmd)
}

func TestDispatchReportsACancelledCallAsCancelledNotTimedOut(t *testing.T) {
	for _, failRun := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		ex := &cancellingExecer{scriptExecer: newScriptExecer(""), cancel: cancel, failRun: failRun}
		res := Dispatch(ctx, ex, "/tmp/function", false, isolation.ExecutionRequest{
			RequestID: "req-cancel",
			Runtime:   isolation.RuntimeNodeJS20,
			Code:      "export default () => 'hi'",
			TimeoutMS: 30000,
		})
		cancel()
		if res.Success || res.ErrorType != isolation.ErrorTypeCancelled {
			t.Fatalf("failRun=%v: result = %+v, want a cancelled result", failRun, res)
		}
	}
}

func TestDispatchStillReportsARealTimeout(t *testing.T) {
	ex := newScriptExecer("")
	ex.runTimedOut = true
	res := Dispatch(context.Background(), ex, "/tmp/function", false, isolation.ExecutionRequest{
		RequestID: "req-timeout",
		Runtime:   isolation.RuntimeNodeJS20,
		Code:      "export default () => 'hi'",
		TimeoutMS: 1000,
	})
	if res.Success || res.ErrorType != isolation.ErrorTypeTimeout {
		t.Fatalf("result = %+v, want a timeout", res)
	}

}
