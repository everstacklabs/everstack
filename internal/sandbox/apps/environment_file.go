package apps

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/everstacklabs/everstack/internal/sandbox/toolbox"
	"github.com/jmoiron/sqlx"
)

// EnvironmentFile has its own quoting rules. Values are literal, including
// newlines, dollar signs and quotes. Never source this file with a shell.
func (env environment) file() []byte {
	escape := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "$", "\\$", "\x60", "\\\x60")
	var out strings.Builder
	for _, v := range env {
		out.WriteString(v.Name)
		out.WriteString("=\"")
		out.WriteString(escape.Replace(v.Value))
		out.WriteString("\"\n")
	}
	return []byte(out.String())
}

// Never send release secrets through a generic exec or file upload. Require
// the runner to verify the exact backend boot while we hold the app lease.
func (s *Service) installEnvironment(ctx context.Context, j job, m machine, run string, env environment) (string, error) {
	emptyWorker := j.Config.Worker && j.Config.VariableVersion == "" && len(env) == 0
	enabled := s.VariablesEnabled() || (emptyWorker && s.WorkersEnabled())
	if !enabled || !toolbox.ValidReleaseID(j.Key) || !toolbox.ValidReleaseID(j.Lease) || run == "" {
		return "", ErrVariablesUnavailable
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if env.linked() && !s.Databases.Active(ctx, j.Tenant) {
		return "", ErrVariablesUnavailable
	}
	// Persist the cleanup identity first. Reacquire the same fences for the
	// transfer so an unpublish between those commits cancels the write.
	fence := func(tx *sqlx.Tx) (sandbox.ReleaseTarget, error) {
		t := sandbox.ReleaseTarget{SandboxID: m.ID, ReleaseID: j.Key}
		err := tx.QueryRowContext(ctx, `SELECT s.tenant_id,COALESCE(s.config->>'owner_run_id','')
 FROM sandbox_instances s JOIN sandbox_apps a ON a.tenant_id=`+owner+`
 WHERE a.tenant_id=$1 AND a.label=$2 AND a.lease=$3 AND a.lease_until>clock_timestamp()+interval '15 seconds'
 AND s.id=$4 AND s.workspace_incarnation=$5 AND s.workspace_run_id=$6 AND s.destroyed_at IS NULL AND `+live+`
 AND ((a.sandbox_id=s.id AND a.incarnation=s.workspace_incarnation AND a.pending_release=$7)
 OR (a.active_release=$7 AND a.published AND EXISTS
 (SELECT 1 FROM sandbox_app_targets t WHERE t.release_id=$7 AND t.sandbox_id=s.id AND t.incarnation=s.workspace_incarnation AND t.wanted
 AND `+eligibleTarget+` AND (t.position>0 OR (a.sandbox_id=s.id AND a.incarnation=s.workspace_incarnation)))))
 FOR SHARE OF s,a`, j.Tenant, j.Label, j.Lease, m.ID, m.Incarnation, run, j.Key).Scan(&t.TenantID, &t.OwnerRunID)
		if err != nil || !t.Valid() {
			return sandbox.ReleaseTarget{}, ErrChanged
		}
		return t, nil
	}
	first, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer first.Rollback()
	t, err := fence(first)
	if err != nil {
		return "", err
	}
	if err = rememberUnit(ctx, first, j, m, run, t); err != nil {
		return "", err
	}
	if err = first.Commit(); err != nil {
		return "", err
	}

	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	current, err := fence(tx)
	if err != nil || current != t {
		return "", ErrChanged
	}
	var tracked bool
	if err = tx.GetContext(ctx, &tracked, `SELECT true FROM sandbox_app_runtime_units
 WHERE release_id=$1 AND sandbox_id=$2 AND owner_run_id=$3 AND lease=$4 AND NOT cleanup FOR SHARE`,
		j.Key, m.ID, t.OwnerRunID, j.Lease); err != nil || !tracked {
		return "", ErrChanged
	}
	content := env.file()
	if emptyWorker {
		// An empty payload means stop to the runner. A comment creates a
		// required file without injecting variables. Removing it on unpublish
		// fences even a delayed systemd-run or an automatic restart.
		content = []byte("# worker\n")
	}
	if err = s.Transport.InstallReleaseEnvironment(ctx, t, content); err != nil {
		return "", ErrVariablesUnavailable
	}
	if env.linked() {
		if err = stageGrant(ctx, tx, j, m, run, t); err == nil {
			err = tx.Commit()
		}
		if err == nil {
			err = s.waitForLink(parent, j, t)
		}
		if err != nil {
			return "", ErrVariablesUnavailable
		}
	}
	return toolbox.ReleaseDirectory + j.Key + ".env", nil
}

// Only releases without runtime variables use the legacy guest exec path.
// Credential-bearing units are stopped by the runner on the recorded boot.
func (s *Service) stopUnit(parent context.Context, id, key string) {
	if !toolbox.ValidReleaseID(key) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 11*time.Second)
	defer cancel()
	_, _ = s.guest(ctx, id, 10*time.Second, "systemctl", "stop", "evs-release-"+key+".service")
}

// Unlike the generic log scrubber, match every sealed value, even short
// ones, and the password portion of connection URLs printed by drivers.
func (env environment) redactor() func(string) string {
	keys := map[string]bool{}
	add := func(value string) {
		if value != "" {
			keys[value] = true
		}
	}
	for _, v := range env {
		if !v.Secret {
			continue
		}
		add(v.Value)
		quoted := strconv.Quote(v.Value)
		add(quoted[1 : len(quoted)-1])
		for line := range strings.SplitSeq(v.Value, "\n") {
			add(strings.TrimSuffix(line, "\r"))
		}
		if u, err := url.Parse(v.Value); err == nil && u.User != nil {
			if pass, ok := u.User.Password(); ok {
				add(pass)
				add(url.QueryEscape(pass))
			}
		}
	}
	if len(keys) == 0 {
		return nil
	}
	parts := make([]string, 0, len(keys))
	for k := range keys {
		parts = append(parts, k)
	}
	slices.SortFunc(parts, func(a, b string) int { return len(b) - len(a) })
	pairs := make([]string, 0, 2*len(keys))
	for _, k := range parts {
		pairs = append(pairs, k, loghistory.Redacted)
	}
	return strings.NewReplacer(pairs...).Replace
}

func (s *Service) releaseRedactor(ctx context.Context, j job, id string) func(string) string {
	base := s.Runtime.ReleaseOutputRedactor(ctx, j.Tenant, id)
	if j.redact == nil {
		return base
	}
	return func(output string) string { return base(j.redact(output)) }
}
