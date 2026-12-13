package coding

import (
	"context"
	"errors"
	"testing"
)

func TestPGTestOnlyIsPinnedAndDoesNotEditOrSpendInference(t *testing.T) {
	s, p, edit := prepared(t)
	ctx := t.Context()
	start := Start{RequestID: "test-once", ProjectID: p.ID, BaseVersion: 1, TestOnly: true}
	for _, bad := range []Start{
		{RequestID: "test-once", ProjectID: p.ID, BaseVersion: 1},
		{RequestID: "test-once", ProjectID: p.ID, BaseVersion: 1, TestOnly: true, Prompt: "change it"},
		{RequestID: "test-once", ProjectID: p.ID, BaseVersion: 1, TestOnly: true, Model: "paid"},
		{RequestID: "test-once", ProjectID: p.ID, BaseVersion: 1, TestOnly: true, MaxAttempts: 2},
	} {
		if _, _, err := s.Start(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("ambiguous run accepted: %v", err)
		}
	}
	task, created, err := s.Start(ctx, start)
	if err != nil || !created || !task.TestOnly() || task.CanSteer() {
		t.Fatalf("start: %v", err)
	}
	edit.RequestID = start.RequestID
	if _, _, err = s.Start(ctx, edit); !errors.Is(err, ErrConflict) {
		t.Fatal("run key reused to spend on a model", err)
	}
	if err := s.Control(ctx, Control{ProjectID: p.ID, TaskID: task.ID, Action: "steer", Message: "Change the code", RequestID: "steer-once"}); !errors.Is(err, ErrConflict) {
		t.Fatal("test was steerable", err)
	}
	calls := 0
	disconnected, closeClient := context.WithCancel(ctx)
	closeClient()
	s.Run(disconnected, task, nil, func(ctx context.Context, src Source, allocated func(string) error) TestResult {
		calls++
		if digest(src) != p.Digest || ctx.Err() != nil {
			t.Fatal("test did not run the pinned source")
		}
		if err := allocated("fixture"); err != nil {
			t.Fatal(err)
		}
		return TestResult{Outcome: "passed", Output: "ok", ComputeStatus: "pending", FirstCommandMS: 3, WorkloadReadyMS: 8}
	})
	replay, fresh, err := s.Start(ctx, start)
	if err != nil || fresh || replay.ID != task.ID || calls != 1 {
		t.Fatalf("duplicate run: %v", err)
	}
	done, err := s.Task(ctx, p.ID, task.ID)
	if err != nil || done.Status != "passed" || done.Diff != "" || done.Suggested != nil || done.ProposedDigest != "" || len(done.Attempts) != 1 || len(done.Events) != 4 {
		t.Fatal("bad test receipt", err, done.Status)
	}
	a := done.Attempts[0]
	if a.SandboxID != "fixture" || a.ModelEstimateUSD != nil || a.Provider != "" || a.WorkloadReadyMS != 8 || a.FirstCommandMS != 3 || a.Output != "ok" {
		t.Fatalf("bad test result: %+v", a)
	}
	if err := s.Control(ctx, Control{ProjectID: p.ID, TaskID: task.ID, Action: "accept", RequestID: "accept-once"}); err == nil {
		t.Fatal("accepted a test-only revision")
	}
	if current, err := s.Project(ctx, p.ID, 0); err != nil || current.Head != 1 || current.Digest != p.Digest {
		t.Fatal("modified source", err)
	}
	if entries, _, err := s.Tasks(ctx, p.ID, 0); err != nil || len(entries) != 1 || !entries[0].TestOnly() {
		t.Fatal("lost run type in summaries", err)
	}
}

func TestPGTestOnlyCancellationAndFailure(t *testing.T) {
	s, p, _ := prepared(t)
	ctx := t.Context()
	for _, status := range []string{"cancelled", "failed"} {
		task, _, err := s.Start(ctx, Start{ProjectID: p.ID, RequestID: "run-" + status, BaseVersion: 1, TestOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		if status == "cancelled" {
			err = s.Control(ctx, Control{ProjectID: p.ID, TaskID: task.ID, Action: "cancel", RequestID: "cancel-before-exec"})
			if err != nil {
				t.Fatal(err)
			}
		}
		s.Run(ctx, task, nil, func(context.Context, Source, func(string) error) TestResult {
			if status == "cancelled" {
				t.Fatal("cancelled task allocated")
			}
			return TestResult{Outcome: "failed", Output: "assertion failed", ComputeStatus: "pending"}
		})
		read, err := s.Task(ctx, p.ID, task.ID)
		if err != nil || read.Status != status || read.CanSteer() || read.Suggested != nil {
			t.Fatal("bad test outcome", err, read.Status)
		}
	}
}

func TestStartFingerprintCompatibility(t *testing.T) {
	// A zero test_only flag cannot invalidate requests saved by older gateways.
	legacy := struct {
		RequestID, ProjectID, Prompt, Model string
		BaseVersion, MaxAttempts            int
	}{"key", "proj", "prompt", "model", 1, 2}
	if digest(legacy) != digest(Start{RequestID: "key", ProjectID: "proj", Prompt: "prompt", Model: "model", BaseVersion: 1, MaxAttempts: 2}) {
		t.Fatal("changed legacy request fingerprint")
	}
}
