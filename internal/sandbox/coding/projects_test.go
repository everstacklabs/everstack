package coding

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/google/uuid"
)

func example() Save {
	return Save{RequestID: "save-once", Name: "Math", Source: Source{Runner: "python", TestPath: "test.py", Files: []File{
		{"test.py", "from app import add\nassert add(2, 3) == 5\n"},
		{"app.py", "def add(x, y):\n    return x - y\n"},
	}}}
}

const validEdit = `{"changes":[{"path":"app.py","content":"def add(x, y):\n    return x + y\n"}]}`

func TestSourceContract(t *testing.T) {
	src, err := example().Source.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	if src.Files[0].Path != "app.py" {
		t.Fatal("inconsistent canonical order")
	}
	for _, path := range []string{"test.py", ".env", "/.git/config", "..", "a/../b.py", "a b.py", "a/.git/info.txt", "a.py;env", "key.pem", "test.py/b.py"} {
		v := example().Source
		v.Files[1].Path = path
		if _, err = v.Canonical(); err == nil {
			t.Errorf("accepted unsafe file %q", path)
		}
	}
	for _, body := range []string{"password = 'hello'", "bad\x00input", "ab\u202Ecd", strings.Repeat("a", 24<<10+1)} {
		v := example().Source
		v.Files[1].Content = body
		if _, err = v.Canonical(); err == nil {
			t.Errorf("accepted invalid %d byte source", len(body))
		}
	}
	for _, out := range []string{validEdit + "{}", strings.Replace(validEdit, "app.py", "test.py", 1), strings.Replace(validEdit, "app.py", "new.py", 1), `{"changes":[{"path":"app.py"}]}`, `{"changes":[{"path":"app.py","content":"token = 'hello'"}]}`, `{"command":"python3"}`} {
		if _, err = proposed(src, out); err == nil {
			t.Errorf("accepted invalid edit %s", out)
		}
	}
	next, err := proposed(src, validEdit)
	if err != nil {
		t.Fatal(err)
	}
	patch, err := Diff(src, next)
	if err != nil || !strings.Contains(patch, "-    return x - y\n+    return x + y\n") || src.Files[0].Content == next.Files[0].Content {
		t.Fatalf("diff: %q / %v", patch, err)
	}
	next.Files[0].Content = strings.TrimSuffix(src.Files[0].Content, "\n")
	patch, _ = Diff(src, next)
	if !strings.Contains(patch, `\ No newline at end of file`) {
		t.Fatal("missing newline change hidden")
	}
	output := outputText(&sandbox.ExecResult{Stdout: "password=sample-value\x00\n" + strings.Repeat("à", 5000)})
	if strings.Contains(output, "sample-value") || !strings.HasSuffix(output, "[output truncated]") {
		t.Fatal("unredacted/unbounded output")
	}
}

func prepared(t *testing.T) (*Store, Project, Start) {
	t.Helper()
	db := pgscratch.New(t, "coding")
	for _, folder := range []string{"sandbox_coding_projects_20261213171000", "sandbox_usage_records_20260225150000"} {
		sql, err := os.ReadFile("../../database/migrations/sql/postgres/" + folder + "/up.sql")
		if err != nil {
			t.Fatal(err)
		}
		pgscratch.MustExec(t, db, string(sql))
	}
	s := New(db.DB, "one")
	p, err := s.Save(t.Context(), example())
	if err != nil {
		t.Fatal(err)
	}
	return s, p, Start{RequestID: "start-once", ProjectID: p.ID, BaseVersion: 1, Prompt: "Fix addition", Model: "test/model", MaxAttempts: 2}
}

func TestPGProjectOwnershipAndVersioning(t *testing.T) {
	s, p, start := prepared(t)
	ctx := t.Context()
	other := New(s.db, "other")
	if _, err := other.Project(ctx, p.ID, 1); !errors.Is(err, ErrMissing) {
		t.Fatal("read another instance", err)
	}
	if _, _, err := other.Start(ctx, start); !errors.Is(err, ErrMissing) {
		t.Fatal("started on another instance", err)
	}
	if err := other.Delete(ctx, p.ID, 1); !errors.Is(err, ErrMissing) {
		t.Fatal("deleted another instance", err)
	}
	again := example()
	slices.Reverse(again.Files)
	retried, err := s.Save(ctx, again)
	if err != nil || retried.ID != p.ID || retried.Digest != p.Digest {
		t.Fatal("save replay", err)
	}
	again.Name = "different"
	if _, err = s.Save(ctx, again); !errors.Is(err, ErrConflict) {
		t.Fatal("reused request ID", err)
	}
	edit := example()
	edit.BaseVersion = 1
	edit.ProjectID = p.ID
	edit.RequestID = uuid.NewString()
	edit.Files[1].Content = "def add(x, y): return x + y\n"
	changed, err := s.Save(ctx, edit)
	if err != nil || changed.Version != 2 || changed.Digest == p.Digest {
		t.Fatal("new revision", err)
	}
	edit.RequestID = uuid.NewString()
	if _, err = s.Save(ctx, edit); !errors.Is(err, ErrConflict) {
		t.Fatal("stale save", err)
	}
	if _, _, err = s.Start(ctx, start); !errors.Is(err, ErrConflict) {
		t.Fatal("stale task", err)
	}
	original, err := s.Project(ctx, p.ID, 1)
	if err != nil || original.Digest != p.Digest || original.Head != 2 {
		t.Fatal("history not immutable", err)
	}
	projects, err := s.Projects(ctx)
	if err != nil || len(projects) != 1 || len(projects[0].Files) != 0 {
		t.Fatal("list", err)
	}
	if err = s.Delete(ctx, p.ID, 1); !errors.Is(err, ErrConflict) {
		t.Fatal("stale delete", err)
	}
	if err = s.Delete(ctx, p.ID, 2); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Project(ctx, p.ID, 1); !errors.Is(err, ErrMissing) {
		t.Fatal("deleted history leaked")
	}
}

func TestPGConcurrentStartCancelAndLease(t *testing.T) {
	s, p, start := prepared(t)
	ctx := t.Context()
	var wg sync.WaitGroup
	started := make(chan Task, 10)
	for i := 0; i < 10; i++ {
		wg.Go(func() {
			task, created, err := s.Start(ctx, start)
			if err != nil {
				t.Error(err)
			}
			if created {
				started <- task
			}
		})
	}
	wg.Wait()
	close(started)
	if len(started) != 1 {
		t.Fatal("duplicate launches", len(started))
	}
	task := <-started
	start.Prompt = "Something else"
	if _, _, err := s.Start(ctx, start); !errors.Is(err, ErrConflict) {
		t.Fatal("mutated retry", err)
	}
	start.RequestID = uuid.NewString()
	if _, _, err := s.Start(ctx, start); !errors.Is(err, ErrBusy) {
		t.Fatal("concurrent run", err)
	}
	if err := s.Delete(ctx, p.ID, 1); !errors.Is(err, ErrBusy) {
		t.Fatal("deleted active task")
	}
	called := make(chan struct{})
	wg.Go(func() {
		s.Run(ctx, task, func(ctx context.Context, _, _, _ string) (Reply, error) {
			close(called)
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
				t.Error("did not cancel provider")
			}
			return Reply{InputTokens: 9}, ctx.Err()
		}, func(context.Context, Source, func(string) error) TestResult {
			t.Error("unexpected sandbox")
			return TestResult{}
		})
	})
	select {
	case <-called:
	case <-time.After(4 * time.Second):
		t.Fatal("provider not started")
	}
	cmd := Control{ProjectID: p.ID, TaskID: task.ID, RequestID: "cancel-once", Action: "cancel"}
	if err := New(s.db, "other").Control(ctx, cmd); !errors.Is(err, ErrMissing) {
		t.Fatal("cross-instance cancellation", err)
	}
	if err := s.Control(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if err := s.Control(ctx, cmd); err != nil {
		t.Fatal("retry cancellation", err)
	}
	done, err := s.Task(ctx, p.ID, task.ID)
	if err != nil || done.Status != "cancelled" || len(done.Attempts) != 1 || done.Attempts[0].InputTokens != 9 {
		t.Fatal("lost cancellation/receipt", err, done.Status)
	}
	next, fresh, err := s.Start(ctx, start)
	if err != nil || !fresh {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE sandbox_coding_tasks SET lease_until=now()-interval '10 seconds' WHERE id=$1`, next.ID); err != nil {
		t.Fatal(err)
	}
	done, err = s.Task(ctx, p.ID, next.ID)
	if err != nil || done.Status != "interrupted" || len(done.Events) != 2 {
		t.Fatal("lost worker", err, done.Status)
	}
	if _, fresh, err = s.Start(ctx, start); err != nil || fresh {
		t.Fatal("interrupted task billed again")
	}
	start.RequestID = uuid.NewString()
	if _, fresh, err = s.Start(ctx, start); err != nil || !fresh {
		t.Fatal("stale lease blocked new work", err)
	}
}

func TestPGDisconnectSteerReviewAndSettlement(t *testing.T) {
	for _, stale := range []bool{false, true} {
		s, p, start := prepared(t)
		ctx := t.Context()
		task, _, err := s.Start(ctx, start)
		if err != nil {
			t.Fatal(err)
		}
		disconnect, cancel := context.WithCancel(ctx)
		cancel()
		calls := 0
		steer := Control{ProjectID: p.ID, TaskID: task.ID, RequestID: "steer-once", Action: "steer", Message: "Add a docstring"}
		s.Run(disconnect, task, func(ctx context.Context, _, _, prompt string) (Reply, error) {
			if ctx.Err() != nil {
				t.Error("disconnect propagated")
			}
			calls++
			text := validEdit
			if calls == 1 {
				for i := 0; i < 2; i++ {
					if e := s.Control(ctx, steer); e != nil {
						t.Error(e)
					}
				}
			} else {
				if strings.Count(prompt, "Add a docstring") != 1 || !strings.Contains(prompt, "test feedback") {
					t.Error("steer/feedback lost")
				}
				text = strings.Replace(text, "def add", "# Sum\\ndef add", 1)
			}
			return Reply{Text: text, InputTokens: 12}, nil
		}, func(ctx context.Context, src Source, allocated func(string) error) TestResult {
			if e := allocated(uuid.NewString()); e != nil {
				t.Error(e)
			}
			return TestResult{Outcome: "passed", Output: "test feedback", ComputeStatus: "pending"}
		})
		done, err := s.Task(ctx, p.ID, task.ID)
		if err != nil || done.Status != "passed" || calls != 2 || len(done.Attempts) != 2 || !strings.Contains(done.Diff, "+# Sum") {
			t.Fatalf("disconnect/steering: %v %d %+v", err, calls, done.Events)
		}
		if done.Attempts[0].SettledComputeUSD != nil {
			t.Fatal("fabricated charge")
		}
		_, err = s.db.ExecContext(ctx, `INSERT INTO sandbox_usage_records(sandbox_id,session_id,tenant_id,backend,lifecycle_event,period_start,period_end,duration_seconds,cost_total_usd)
            VALUES($1,'s','one','docker','destroy',now(),now(),6,0.125),($1,'s','other','docker','destroy',now(),now(),6,1000)`, done.Attempts[0].SandboxID)
		if err != nil {
			t.Fatal(err)
		}
		done, err = s.Task(ctx, p.ID, task.ID)
		if err != nil || done.Attempts[0].SettledComputeUSD == nil || *done.Attempts[0].SettledComputeUSD != 0.125 || done.Attempts[1].SettledComputeUSD != nil {
			t.Fatal("cross-instance or missing settlement", err)
		}
		head, err := s.Project(ctx, p.ID, 0)
		if err != nil || head.Version != 1 {
			t.Fatal("auto-applied diff")
		}
		cmd := Control{ProjectID: p.ID, TaskID: task.ID, RequestID: "accept-once", Action: "accept", ProposedDigest: "other"}
		if err = s.Control(ctx, cmd); !errors.Is(err, ErrConflict) {
			t.Fatal("unchecked digest", err)
		}
		cmd.ProposedDigest = done.ProposedDigest
		if stale {
			save := example()
			save.ProjectID = p.ID
			save.RequestID = uuid.NewString()
			save.BaseVersion = 1
			if _, err = s.Save(ctx, save); err != nil {
				t.Fatal(err)
			}
			if err = s.Control(ctx, cmd); !errors.Is(err, ErrConflict) {
				t.Fatal("accepted stale diff", err)
			}
			continue
		}
		for i := 0; i < 2; i++ {
			if err = s.Control(ctx, cmd); err != nil {
				t.Fatal(err)
			}
		}
		head, err = s.Project(ctx, p.ID, 0)
		if err != nil || head.Version != 2 || head.Digest != cmd.ProposedDigest {
			t.Fatal("wrong published version", err)
		}
		if replay, fresh, err := s.Start(ctx, start); err != nil || fresh || replay.Status != "accepted" {
			t.Fatal("lost start replay", err)
		}
		list, more, err := s.Tasks(ctx, p.ID, 0)
		if err != nil || more || len(list) != 1 || len(list[0].Events) != 0 || list[0].Prompt != "" {
			t.Fatal("history", err)
		}
	}
}
