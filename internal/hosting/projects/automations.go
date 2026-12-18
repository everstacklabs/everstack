package projects

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
)

type Automation struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	SandboxID string `json:"sandbox_id,omitempty"`
	Name      string `json:"name"`
	Schedule  string `json:"schedule,omitempty"`
	Event     string `json:"event,omitempty"`
	Command   string `json:"command,omitempty"`
}

type AutomationConflict struct {
	Automations []Automation
	Fingerprint string
	message     string
}

func (c *AutomationConflict) Error() string { return c.message }

var ErrAutomationLimit = errors.New("Reduce the number or size of scheduled jobs, webhooks or database links before changing production.")

type reviewQuery struct {
	sql     string
	args    []any
	scope   []string
	message string
}

// Lock the enabled definitions in this placement transaction. Never select
// signing keys, callback paths, saved environment variables or run history.
// An existing production placement in this project has already been reviewed.
const automationSQL = `WITH review AS (
 SELECT NOT EXISTS (
   SELECT 1 FROM hosting_placements p JOIN hosting_environments e
     ON e.id=p.environment_id AND e.project_id=p.project_id AND e.tenant_id=p.tenant_id
   WHERE p.tenant_id=$1 AND p.project_id=$3 AND p.sandbox_id=$4 AND p.incarnation=$5 AND e.kind='production'
 ) AS needed
), crons AS (
 SELECT id,sandbox_id,name,schedule,command
 FROM sandbox_crons WHERE tenant_id=$1 AND sandbox_id=ANY($2::text[]) AND enabled AND (SELECT needed FROM review)
 ORDER BY id LIMIT 201 FOR SHARE
), hooks AS (
 SELECT id,sandbox_id,COALESCE(replace(name,NULLIF(secret,''),'[REDACTED]'),name) AS name,
   CASE WHEN octet_length(command)<=16384 THEN COALESCE(replace(command,NULLIF(secret,''),'[REDACTED]'),command) END AS command,
   CASE WHEN octet_length(command)<=16384 THEN sha256(convert_to(jsonb_build_array(name,command)::text,'UTF8')) END AS digest
 FROM sandbox_webhooks WHERE tenant_id=$1 AND sandbox_id=ANY($2::text[]) AND enabled AND (SELECT needed FROM review)
 ORDER BY id LIMIT 201 FOR SHARE
)
SELECT 'cron' AS kind,id,sandbox_id,name,schedule,'' AS event,
 CASE WHEN octet_length(command)<=16384 THEN command END AS command,CASE WHEN octet_length(command)<=16384 THEN sha256(convert_to(jsonb_build_array(name,schedule,command)::text,'UTF8')) END AS digest
FROM crons
UNION ALL SELECT 'webhook',id,sandbox_id,name,'','incoming_webhook',command,digest FROM hooks
ORDER BY kind,id LIMIT 201`

func confirmAutomations(ctx context.Context, tx *sqlx.Tx, tenant, project, inc string, pool []string, in Placement) error {
	q := reviewQuery{
		sql: automationSQL, args: []any{tenant, pq.Array(pool), project, in.SandboxID, inc},
		scope:   []string{tenant, project, in.SandboxID, inc, in.ServiceID},
		message: "Review and confirm the scheduled jobs and webhooks before placing this machine in production.",
	}
	if in.ServiceID != "" {
		q.sql = linkedAppsSQL
		q.args = []any{tenant, in.ServiceID, project}
		q.message = "Review and confirm the linked apps before placing this database in production."
	}
	return q.confirm(ctx, tx, in.AutomationFingerprint)
}

func (q reviewQuery) confirm(ctx context.Context, tx *sqlx.Tx, expected string) error {
	rows, err := tx.QueryContext(ctx, q.sql, q.args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	review := &AutomationConflict{Automations: make([]Automation, 0), message: q.message}
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	if err = encoder.Encode(q.scope); err != nil {
		return err
	}
	var size int
	for rows.Next() {
		var a Automation
		var command *string
		var digest []byte
		if err = rows.Scan(&a.Kind, &a.ID, &a.SandboxID, &a.Name, &a.Schedule, &a.Event, &command, &digest); err != nil {
			return err
		}
		if command == nil || len(review.Automations) >= 200 {
			return ErrAutomationLimit
		}
		size += len(*command) + len(a.Name) + len(a.Schedule)
		if size > 256<<10 {
			return ErrAutomationLimit
		}
		a.Name = loghistory.RedactJobText(a.Name)
		a.Schedule = loghistory.RedactJobText(a.Schedule)
		a.Command = loghistory.RedactJobText(*command)
		review.Automations = append(review.Automations, a)
		// Changing a redacted argument must also invalidate the confirmation.
		if err = encoder.Encode(a); err != nil {
			return err
		}
		hash.Write(digest)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(review.Automations) == 0 && expected == "" {
		return nil
	}
	review.Fingerprint = hex.EncodeToString(hash.Sum(nil))
	if expected != review.Fingerprint {
		return review
	}
	return nil
}
