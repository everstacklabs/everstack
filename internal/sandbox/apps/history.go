package apps

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"
)

type ReleaseState string

const (
	ReleaseQueued    ReleaseState = "queued"
	ReleaseBuilding  ReleaseState = "building"
	ReleaseLive      ReleaseState = "live"
	ReleaseFailed    ReleaseState = "failed"
	ReleaseRetired   ReleaseState = "retired"
	ReleaseUnhealthy ReleaseState = "unhealthy"
)

var ErrHistoryPage = errors.New("invalid deployment history cursor or limit")

type HistoryPage struct {
	Cursor string
	Limit  int
}

type Release struct {
	VariableChanges pq.StringArray `db:"variable_changes" json:"variable_changes,omitempty"`
	ID              string         `json:"id"`
	State           ReleaseState   `json:"state"`
	Detail          string         `json:"detail"`
	Kind            string         `json:"kind"`
	Worker          bool           `json:"worker,omitempty"`
	Commit          string         `json:"commit,omitempty"`
	CommitSHA       string         `db:"commit_sha" json:"commit_sha,omitempty"`
	CommitAuthor    string         `db:"commit_author" json:"commit_author,omitempty"`
	CommitMessage   string         `db:"commit_message" json:"commit_message,omitempty"`
	Repo            string         `json:"repo,omitempty"`
	Ref             string         `json:"ref,omitempty"`
	InstallationID  int64          `db:"installation_id" json:"installation_id,omitempty"`
	Build           string         `json:"build"`
	Start           string         `json:"start"`
	Port            int            `json:"port"`
	HealthPath      string         `db:"health_path" json:"health_path"`
	Pool            pq.StringArray `json:"pool"`
	Machines        pq.StringArray `json:"machines"`
	Minimum         int            `json:"minimum"`
	RPM             int            `json:"rpm"`
	CreatedBy       string         `db:"created_by" json:"created_by,omitempty"`
	Created         time.Time      `db:"created_at" json:"created_at"`
	QueuedAt        time.Time      `db:"queued_at" json:"queued_at"`
	StartedAt       *time.Time     `db:"started_at" json:"started_at,omitempty"`
	CheckoutAt      *time.Time     `db:"checkout_at" json:"checkout_at,omitempty"`
	BuildAt         *time.Time     `db:"build_at" json:"build_at,omitempty"`
	ReadinessAt     *time.Time     `db:"readiness_at" json:"readiness_at,omitempty"`
	LiveAt          *time.Time     `db:"live_at" json:"live_at,omitempty"`
	FinishedAt      *time.Time     `db:"finished_at" json:"finished_at,omitempty"`
	DurationMs      *int64         `db:"duration_ms" json:"duration_ms,omitempty"`
}

const releaseFields = `id,state,detail,commit_sha,commit_sha AS commit,created_at,created_at AS queued_at,
 COALESCE((spec->>'worker')::boolean,false) AS worker,
 ARRAY(SELECT jsonb_array_elements_text(spec->'variable_changes')) AS variable_changes,
 created_by,started_at,checkout_at,build_at,readiness_at,live_at,finished_at,commit_author,commit_message,
 (EXTRACT(EPOCH FROM (finished_at-started_at))*1000)::bigint AS duration_ms,
 CASE WHEN COALESCE(spec->>'start','')='' THEN 'running_port'
      WHEN COALESCE(spec->>'repo','')='' THEN 'workspace' ELSE 'github' END AS kind,
 COALESCE(spec->>'repo','') AS repo,COALESCE(spec->>'ref','') AS ref,
 COALESCE((spec->>'installation_id')::bigint,0) AS installation_id,
 COALESCE(spec->>'build','') AS build,COALESCE(spec->>'start','') AS start,
 COALESCE((spec->>'Port')::int,0) AS port,COALESCE(spec->>'Health','') AS health_path,
 COALESCE((spec->>'minimum')::int,0) AS minimum,COALESCE((spec->>'rpm')::int,0) AS rpm,
 ARRAY(SELECT jsonb_array_elements_text(COALESCE(NULLIF(spec->'pool','null'),'[]'))) AS pool,
 ARRAY(SELECT machine->>'ID'
       FROM jsonb_array_elements(COALESCE(NULLIF(spec->'Machines','null'),'[]')) AS machine) AS machines`

// Release returns a single entry using the same projection and active target
// health as the deployment's history.
func (s *Service) Release(ctx context.Context, tenant, id, releaseID string) (Release, error) {
	d, err := s.deploymentStatus(ctx, tenant, id)
	if err != nil {
		return Release{}, err
	}
	var r Release
	if err := s.DB.GetContext(ctx, &r, `SELECT `+releaseFields+`
 FROM sandbox_app_releases WHERE app_label=$1 AND id=$2`, d.Label, releaseID); err != nil {
		return Release{}, err
	}
	if r.ID == d.Active && d.Active != d.PortRelease {
		d.History = []Release{r}
		if err := s.detailsHealth(ctx, &d); err != nil {
			return Release{}, err
		}
		r = d.History[0]
	}
	return r, nil
}

func (s *Service) details(ctx context.Context, d *Deployment, page HistoryPage) error {
	if page.Limit == 0 {
		page.Limit = 12
	}
	if page.Limit < 1 || page.Limit > 100 {
		return ErrHistoryPage
	}
	var before *time.Time
	if page.Cursor != "" {
		var created time.Time
		err := s.DB.GetContext(ctx, &created, `SELECT created_at FROM sandbox_app_releases WHERE app_label=$1 AND id=$2`, d.Label, page.Cursor)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrHistoryPage
		}
		if err != nil {
			return err
		}
		before = &created
	}
	if err := s.DB.SelectContext(ctx, &d.History, `SELECT `+releaseFields+`
 FROM sandbox_app_releases WHERE app_label=$1
 AND ($2::timestamptz IS NULL OR ((created_at,id)<($2,$3) AND id<>$5))
 ORDER BY created_at DESC,id DESC LIMIT $4`, d.Label, before, page.Cursor, page.Limit+2, d.Active); err != nil {
		return err
	}
	if len(d.History) > page.Limit {
		for _, r := range d.History[page.Limit:] {
			if r.ID != d.Active {
				d.NextCursor = d.History[page.Limit-1].ID
				break
			}
		}
		d.History = d.History[:page.Limit]
	}
	if page.Cursor == "" && d.Active != "" {
		// Preserve the current deployment on the first page even when many
		// newer candidates failed. Later pages skip this extra row.
		found := false
		for _, r := range d.History {
			found = found || r.ID == d.Active
		}
		if !found {
			var active Release
			err := s.DB.GetContext(ctx, &active, `SELECT `+releaseFields+` FROM sandbox_app_releases WHERE app_label=$1 AND id=$2`, d.Label, d.Active)
			if err == nil {
				d.History = append(d.History, active)
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
	}
	return s.detailsHealth(ctx, d)
}

func (s *Service) detailsHealth(ctx context.Context, d *Deployment) error {
	switch {
	case d.Active != "" && d.Active != d.PortRelease:
		if err := s.DB.SelectContext(ctx, &d.Targets, `SELECT t.sandbox_id AS id,t.wanted,t.detail,
 COALESCE(t.ready_until>now() AND t.run_id=s.workspace_run_id AND t.incarnation=s.workspace_incarnation AND a.tenant_id=`+owner+` AND `+live+` AND `+eligibleTarget+`,false) AS ready
 FROM sandbox_app_targets t JOIN sandbox_instances s ON s.id=t.sandbox_id
 JOIN sandbox_apps a ON a.active_release=t.release_id WHERE t.release_id=$1 ORDER BY position`, d.Active); err != nil {
			return err
		}
		for _, target := range d.Targets {
			if d.Published && target.Ready && target.Wanted {
				d.setActiveHealth(true)
				return nil
			}
		}
		d.setActiveHealth(false)
	case d.Published:
		d.State = ReleaseLive
	case d.Active != "":
		d.setActiveHealth(false)
	case d.Pending != "":
		d.State = ReleaseBuilding
	default:
		err := s.DB.GetContext(ctx, &d.State, `SELECT state FROM sandbox_app_releases WHERE app_label=$1 ORDER BY created_at DESC,id DESC LIMIT 1`, d.Label)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}

func (d *Deployment) setActiveHealth(healthy bool) {
	d.Healthy = &healthy
	d.State = ReleaseLive
	if !healthy {
		d.State = ReleaseUnhealthy
	}
	for i := range d.History {
		if d.History[i].ID == d.Active {
			d.History[i].State = d.State
			if !healthy && d.History[i].Detail == "" {
				d.History[i].Detail = "No healthy deployment target"
			}
			break
		}
	}
}
