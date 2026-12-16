package projects

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"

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
	database    bool
}

func (c *AutomationConflict) Error() string {
	if c.database {
		return "Review and confirm the linked apps before placing this database in production."
	}
	return "Review and confirm the scheduled jobs and webhooks before placing this machine in production."
}

// A connection URL is sensitive even after the password has been removed.
var connectionURL = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s"'<>]+`)

func safeHostingText(text string) string {
	return connectionURL.ReplaceAllString(loghistory.RedactString(text), loghistory.Redacted)
}

var ErrAutomationLimit = errors.New("Reduce the number or size of scheduled jobs, webhooks or linked apps before placing this resource in production.")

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
	query := automationSQL
	args := []any{tenant, pq.Array(pool), project, in.SandboxID, inc}
	if in.ServiceID != "" {
		query = linkedAppsSQL
		args = []any{tenant, in.ServiceID, project}
	}
	if err != nil {
		return err
	}
	defer rows.Close()

	review := &AutomationConflict{Automations: make([]Automation, 0), database: in.ServiceID != ""}
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	if err = encoder.Encode([]string{tenant, project, in.SandboxID, inc, in.ServiceID}); err != nil {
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
		a.Name = safeHostingText(a.Name)
		a.Schedule = safeHostingText(a.Schedule)
		a.Command = safeHostingText(*command)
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
	if len(review.Automations) == 0 && in.AutomationFingerprint == "" {
		return nil
	}
	review.Fingerprint = hex.EncodeToString(hash.Sum(nil))
	if in.AutomationFingerprint != review.Fingerprint {
		return review
	}
	return nil
}
