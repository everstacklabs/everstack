package coding

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type Event struct {
	At            time.Time
	Kind, Message string
}

type Attempt struct {
	Outcome                         string
	Provider                        string
	InputTokens, OutputTokens       int
	ModelEstimateUSD                *float64
	SandboxID, Output               string
	FirstCommandMS, WorkloadReadyMS int
	ComputeStatus                   string
	SettledComputeUSD               *float64 `json:"-"`
	ComputeSeconds                  int      `json:"-"`
}

type Transcript struct {
	Prompt               string
	MaxAttempts          int
	Events               []Event
	Attempts             []Attempt
	Suggested            *Source `json:",omitempty"`
	Diff, ProposedDigest string
	AcceptedVersion      int
	Guidance             []string
	Controls             map[string]string
}

type Task struct {
	ProjectID, ID string
	BaseVersion   int
	Status, Model string
	CreatedAt     time.Time
	FinishedAt    *time.Time
	Transcript
}

func (t *Task) event(kind, message string) {
	t.Events = append(t.Events, Event{time.Now().UTC(), kind, message})
}
func (t *Task) finish(status, message string) {
	t.Status = status
	t.event(status, message)
	t.FinishedAt = &t.Events[len(t.Events)-1].At
}
func (t *Task) active() bool { return t.Status == "running" || t.Status == "cancelling" }

// A model is required for every editing task. An empty model persists an
// offline test run in both summaries and full transcripts, including on replay.
func (t Task) TestOnly() bool { return t.Model == "" }

func (t *Task) CanSteer() bool {
	return !t.TestOnly() && t.Status == "running" && len(t.Attempts) < t.MaxAttempts && len(t.Controls) < 12
}

const taskCols = `project_id,id,base_version,status,model,created_at,finished_at,lease_until,lease_until<=clock_timestamp()`
const active = `status IN ('running','cancelling')`

func scanTask(row scanner, full bool) (Task, error) {
	var t Task
	var lease time.Time
	var expired bool
	var data []byte
	args := []any{&t.ProjectID, &t.ID, &t.BaseVersion, &t.Status, &t.Model, &t.CreatedAt, &t.FinishedAt, &lease, &expired}
	if full {
		args = append(args, &data)
	}
	if err := row.Scan(args...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Task{}, ErrMissing
		}
		return Task{}, err
	}
	if full {
		if err := json.Unmarshal(data, &t.Transcript); err != nil {
			return Task{}, err
		}
	}
	if t.active() && expired {
		t.Status = "interrupted"
		t.FinishedAt = &lease
	}
	if full && t.Status == "interrupted" && t.FinishedAt != nil {
		t.Events = append(t.Events, Event{*t.FinishedAt, "interrupted", "Worker disconnected. No automatic retry. Check usage before running again."})
	}
	return t, nil
}

func (s *Store) task(ctx context.Context, q queryer, project, id string, lock bool) (Task, error) {
	if s.owner == "" || !requestID.MatchString(project) || !requestID.MatchString(id) {
		return Task{}, ErrMissing
	}
	query := `SELECT ` + taskCols + `,transcript FROM sandbox_coding_tasks WHERE tenant_id=$1 AND project_id=$2 AND id=$3`
	if lock {
		query += " FOR UPDATE"
	}
	return scanTask(q.QueryRowContext(ctx, query, s.owner, project, id), true)
}

// Read settled charges from the same ledger as Usage. An absent record after
// cleanup is pending or unavailable, never a zero-dollar receipt.
func (s *Store) Task(ctx context.Context, project, id string) (Task, error) {
	t, err := s.task(ctx, s.db, project, id, false)
	if err != nil {
		return Task{}, err
	}
	ids := []string{}
	for _, a := range t.Attempts {
		if a.SandboxID != "" {
			ids = append(ids, a.SandboxID)
		}
	}
	if len(ids) == 0 {
		return t, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT sandbox_id,sum(cost_total_usd),sum(duration_seconds)
        FROM sandbox_usage_records WHERE tenant_id=$1 AND sandbox_id=ANY($2) GROUP BY sandbox_id`, s.owner, pq.Array(ids))
	if err != nil {
		return Task{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var machine string
		var usd float64
		var seconds int
		if err := rows.Scan(&machine, &usd, &seconds); err != nil {
			return Task{}, err
		}
		for i := range t.Attempts {
			a := &t.Attempts[i]
			if a.SandboxID == machine {
				a.SettledComputeUSD = &usd
				a.ComputeSeconds = seconds
				if a.ComputeStatus != "cleanup_pending" {
					a.ComputeStatus = "settled"
				}
			}
		}
	}
	return t, rows.Err()
}

func (s *Store) Tasks(ctx context.Context, project string, offset int) ([]Task, bool, error) {
	if offset < 0 || offset > 1000 {
		return nil, false, invalid("invalid history offset")
	}
	if _, err := s.Project(ctx, project, 0); err != nil {
		return nil, false, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+taskCols+` FROM sandbox_coding_tasks WHERE tenant_id=$1 AND project_id=$2 ORDER BY created_at DESC,id DESC LIMIT 21 OFFSET $3`, s.owner, project, offset)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var tasks []Task
	for rows.Next() {
		task, err := scanTask(rows, false)
		if err != nil {
			return nil, false, err
		}
		if len(tasks) == 20 {
			return tasks, true, nil
		}
		tasks = append(tasks, task)
	}
	return tasks, false, rows.Err()
}

func (s *Store) expire(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `UPDATE sandbox_coding_tasks SET status='interrupted',finished_at=lease_until
        WHERE tenant_id=$1 AND `+active+` AND lease_until<=clock_timestamp()`, s.owner)
	return err
}

type Start struct {
	RequestID, ProjectID, Prompt, Model string
	BaseVersion, MaxAttempts            int
	TestOnly                            bool `json:",omitempty"` // keep fingerprints for pre-existing requests stable
}

// Start returns true exactly once. A retry after a lost response always
// returns the previous task, even if the project has subsequently advanced.
func (s *Store) Start(ctx context.Context, in Start) (Task, bool, error) {
	if in.MaxAttempts == 0 {
		in.MaxAttempts = 1
	}
	in.Prompt = strings.TrimSpace(in.Prompt)
	if !requestID.MatchString(in.RequestID) || in.BaseVersion <= 0 {
		return Task{}, false, invalid("supply a request ID and a saved project version")
	}
	if in.TestOnly {
		if in.Model != "" || in.Prompt != "" || in.MaxAttempts != 1 {
			return Task{}, false, invalid("test runs take no model or instructions and run exactly once")
		}
	} else if !modelName.MatchString(in.Model) || !validText(in.Model, 160) ||
		in.MaxAttempts < 1 || in.MaxAttempts > 3 || in.Prompt == "" || !validText(in.Prompt, 4000) {
		return Task{}, false, invalid("supply a request ID, version, model, 1 to 3 attempts and instructions without credentials (4,000 bytes maximum)")
	}
	var task Task
	var created bool
	err := s.write(ctx, func(tx *sql.Tx) error {
		fp := digest(in)
		var existing, id string
		err := tx.QueryRowContext(ctx, `SELECT id,fingerprint FROM sandbox_coding_tasks WHERE tenant_id=$1 AND project_id=$2 AND request_id=$3`, s.owner, in.ProjectID, in.RequestID).Scan(&id, &existing)
		if err == nil {
			if fp != existing {
				return ErrConflict
			}
			task, err = s.task(ctx, tx, in.ProjectID, id, false)
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		p, err := s.get(ctx, tx, in.ProjectID, 0)
		if err != nil {
			return err
		}
		if p.Head != in.BaseVersion {
			return ErrConflict
		}
		if err = s.expire(ctx, tx); err != nil {
			return err
		}
		var count, total int
		var busy bool
		if err = tx.QueryRowContext(ctx, `SELECT count(*),coalesce(bool_or(project_id=$2),false) FROM sandbox_coding_tasks WHERE tenant_id=$1 AND `+active, s.owner, p.ID).Scan(&count, &busy); err != nil {
			return err
		}
		if count >= 2 || busy {
			return ErrBusy
		}
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM sandbox_coding_tasks WHERE tenant_id=$1 AND project_id=$2`, s.owner, p.ID).Scan(&total); err != nil {
			return err
		}
		if total >= 1000 {
			return ErrQuota
		}
		task = Task{ProjectID: p.ID, ID: uuid.NewString(), BaseVersion: p.Version, Status: "running", Model: in.Model,
			Transcript: Transcript{Prompt: in.Prompt, MaxAttempts: in.MaxAttempts, Controls: map[string]string{}}}
		task.event("started", "Task started from a pinned revision.")
		data, err := json.Marshal(task.Transcript)
		if err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO sandbox_coding_tasks(tenant_id,project_id,id,base_version,request_id,fingerprint,status,model,lease_until,transcript)
            VALUES($1,$2,$3,$4,$5,$6,'running',$7,clock_timestamp()+interval '60 seconds',$8) RETURNING created_at`,
			s.owner, p.ID, task.ID, p.Version, in.RequestID, fp, in.Model, string(data)).Scan(&task.CreatedAt)
		created = err == nil
		return err
	})
	return task, created && err == nil, err
}

// Each transition starts from the current locked row so a cancellation or
// steering request cannot be overwritten by a slow model or guest.
func (s *Store) update(ctx context.Context, project, id string, fn func(*Task, *sql.Tx) error) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		t, err := s.task(ctx, tx, project, id, true)
		if err != nil {
			return err
		}
		if t.Status == "interrupted" {
			return ErrInterrupted
		}
		if err = fn(&t, tx); err != nil {
			return err
		}
		data, err := json.Marshal(t.Transcript)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE sandbox_coding_tasks SET status=$4,transcript=$5,finished_at=$6 WHERE tenant_id=$1 AND project_id=$2 AND id=$3`, s.owner, project, id, t.Status, string(data), t.FinishedAt)
		return err
	})
}

type Control struct {
	ProjectID, TaskID, RequestID, Action, Message, ProposedDigest string
}

func (s *Store) Control(ctx context.Context, in Control) error {
	in.Message = strings.TrimSpace(in.Message)
	if !requestID.MatchString(in.RequestID) || !validText(in.Message, 1000) ||
		(in.Action == "steer") != (in.Message != "") || (in.Action == "accept") != (in.ProposedDigest != "") {
		return invalid("supply a request ID and only the message or digest required for the action")
	}
	return s.update(ctx, in.ProjectID, in.TaskID, func(t *Task, tx *sql.Tx) error {
		fp := digest(in)
		if previous, ok := t.Controls[in.RequestID]; ok {
			if previous != fp {
				return ErrConflict
			}
			return nil
		}
		switch in.Action {
		case "cancel":
			if t.Status != "running" {
				return ErrConflict
			}
			t.Status = "cancelling"
			t.event("cancelling", "Cancellation requested. Waiting for cleanup.")
		case "steer":
			if !t.CanSteer() {
				return ErrConflict
			}
			t.Guidance = append(t.Guidance, in.Message)
			t.event("steer", in.Message)
		case "accept":
			if t.TestOnly() || t.Status != "passed" || t.Suggested == nil || t.ProposedDigest != in.ProposedDigest {
				return ErrConflict
			}
			base, err := s.get(ctx, tx, t.ProjectID, 0)
			if err != nil {
				return err
			}
			if base.Head != t.BaseVersion {
				return ErrConflict
			}
			src, err := t.Suggested.Canonical()
			if err != nil || digest(src) != t.ProposedDigest {
				return ErrConflict
			}
			patch, err := Diff(base.Source, src)
			if err != nil || patch == "" || patch != t.Diff {
				return ErrConflict
			}
			p, err := s.appendVersion(ctx, tx, t.ProjectID, t.BaseVersion, src, "accept:"+t.ID, fp)
			if err != nil {
				return err
			}
			t.AcceptedVersion = p.Version
			t.Status = "accepted"
			t.event("accepted", "Reviewed changes saved as a new version.")
		default:
			return invalid("choose steer, cancel or accept")
		}
		t.Controls[in.RequestID] = fp
		return nil
	})
}
