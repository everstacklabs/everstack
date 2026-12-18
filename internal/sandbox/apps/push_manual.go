package apps

import (
	"context"
	"errors"
	"strings"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/jmoiron/sqlx"
)

// A previous push has an immutable identity. A manual release has only a
// name and optional installation. Compare those hints here and also require
// GitHub to verify the commit by numeric repository ID before admission.
func (r pushRule) matchesSource(a pushApp, src pushSource) bool {
	if a.Active == r.Approved {
		return true
	}
	if m := a.Config.Push; m != nil {
		expected := r.marker(src)
		expected.Run, expected.SHA = m.Run, a.Commit
		return *m == expected
	}
	url, err := sandbox.GitHubCloneURL(a.Config.Repo)
	name, otherErr := sandbox.GitHubCloneURL(src.FullName)
	return err == nil && otherErr == nil && strings.EqualFold(url, name) && a.Config.Ref == src.Branch &&
		!commitPattern.MatchString(a.Config.Ref) &&
		(a.Config.InstallationID == 0 || a.Config.InstallationID == src.Installation)
}

// Call with the app locked after a successful manual publication. A failed
// candidate cannot replace the reviewed serving spec or refresh consent.
func (s *Service) manualPushChange(ctx context.Context, tx *sqlx.Tx, tenant, id, label, actor string, unpublish bool) error {
	if !s.PushEnabled(tenant) {
		return nil
	}
	r, src, err := lockPushRule(ctx, tx, tenant, label)
	if err != nil || !r.Enabled {
		return err
	}
	if !unpublish {
		a, err := loadPushApp(ctx, tx, tenant, id, false)
		if err != nil && !errors.Is(err, projects.ErrNotFound) && !errors.Is(err, ErrPushConflict) {
			return err
		}
		if err == nil && r.matchesSettings(a) && r.matchesSource(a, src) {
			if r.Desired == "" {
				return nil
			}
			if a.Commit == r.Tip.String {
				e := pushEvent{pushMarker: r.marker(src), Trigger: "manual"}
				if err = supersedeWaiting(ctx, tx, e); err != nil {
					return err
				}
				_, err = tx.ExecContext(ctx, `UPDATE hosting_push_rules SET desired_run_id=NULL
 WHERE tenant_id=$1 AND rule_id=$2 AND revision=$3`, tenant, r.ID, r.Revision)
				return err
			}
			_, err = tx.ExecContext(ctx, `UPDATE hosting_push_runs SET expected_active_id=$5
 WHERE tenant_id=$1 AND rule_id=$2 AND rule_revision=$3 AND run_id=$4 AND state='waiting'`, tenant, r.ID, r.Revision, r.Desired, a.Active)
			return err
		}
	}
	if actor == "" {
		actor = "manual"
	}
	return disablePush(ctx, tx, r, src, actor, pushDrift)
}
