package serve

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox/volstore"
	"github.com/stretchr/testify/require"
)

func TestPlacementAutomationConfirmation(t *testing.T) {
	h := hostingFixture(t)
	h.productionPool(t)
	db := h.store.DB
	pgscratch.MustExec(t, db, `DELETE FROM hosting_placements WHERE tenant_id='one' AND sandbox_id='one-main';
 INSERT INTO sandbox_crons(tenant_id,sandbox_id,session_id,name,schedule,command,enabled) VALUES
 ('one','one-main','session-one-main','nightly','0 3 * * *','backup',true),
 ('one','one-main','session-one-main','paused','0 4 * * *','DO_NOT_RETURN',false),
 ('two','two-main','session-two-main','outside','0 4 * * *','DO_NOT_RETURN',true);
 INSERT INTO sandbox_webhooks(tenant_id,sandbox_id,session_id,name,path,secret,command)
 VALUES ('one','one-peer','session-one-peer','refresh','DO_NOT_RETURN-path','DO_NOT_RETURN-secret','sync'),
 ('one','one-spare','session-one-spare','elsewhere','unused','unused','DO_NOT_RETURN');`)
	owner := hostingCallers[0].context(t.Context(), "one")
	p, err := h.store.Create(owner, "one", "user", "target", "Target")
	require.NoError(t, err)
	path := projectRoot + "/" + p.ID + "/environments/" + p.ProductionID + "/placements"
	place := func(fingerprint string, want int) string {
		t.Helper()
		body := `{"sandbox_id":"one-main","name":"Web","slug":"web","revision":1`
		if fingerprint != "" {
			body += fmt.Sprintf(`,"automation_fingerprint":%q`, fingerprint)
		}
		return h.call(t, owner, "POST", path, body+"}", want)
	}
	type confirmation struct {
		Code        string              `json:"code"`
		Fingerprint string              `json:"fingerprint"`
		Automations []map[string]string `json:"automations"`
	}
	conflict := func(fingerprint string) confirmation {
		t.Helper()
		var c confirmation
		require.NoError(t, json.Unmarshal([]byte(place(fingerprint, 409)), &c))
		require.Equal(t, "automation_confirmation_required", c.Code)
		require.Regexp(t, "^[a-f0-9]{64}$", c.Fingerprint)
		var count int
		require.NoError(t, db.Get(&count, `SELECT count(*) FROM hosting_components WHERE project_id=$1`, p.ID))
		require.Zero(t, count)
		return c
	}
	first := conflict("")
	require.Equal(t, []map[string]string{
		{"id": "1", "kind": "cron", "name": "nightly", "sandbox_id": "one-main", "schedule": "0 3 * * *", "command": "backup"},
		{"id": "1", "kind": "webhook", "name": "refresh", "sandbox_id": "one-peer", "event": "incoming_webhook", "command": "sync"},
	}, first.Automations)
	require.Equal(t, first, conflict(""))
	h.call(t, hostingCallers[2].context(t.Context(), "one"), "POST", path, `{"revision":1,"sandbox_id":"one-main","slug":"web","name":"Web"}`, 403)
	pgscratch.MustExec(t, db, `UPDATE sandbox_webhooks SET command='sync --key DO_NOT_RETURN-secret' WHERE id=1`)
	second := conflict(first.Fingerprint)
	require.NotEqual(t, first.Fingerprint, second.Fingerprint)
	require.Contains(t, second.Automations[1]["command"], "sync")
	pgscratch.MustExec(t, db, `UPDATE sandbox_crons SET enabled=false; UPDATE sandbox_webhooks SET enabled=false`)
	empty := conflict(second.Fingerprint)
	require.Equal(t, []map[string]string{}, empty.Automations)
	pgscratch.MustExec(t, db, `UPDATE sandbox_crons SET enabled=true,command='env API_TOKEN=DO_NOT_RETURN-value backup postgres://database/DO_NOT_RETURN' WHERE id=1`)
	current := conflict(empty.Fingerprint)
	require.Len(t, current.Automations, 1)
	pgscratch.MustExec(t, db, `UPDATE sandbox_crons SET command='env API_TOKEN=DO_NOT_RETURN-replaced backup postgres://database/DO_NOT_RETURN' WHERE id=1`)
	changed := conflict(current.Fingerprint)
	require.Equal(t, current.Automations, changed.Automations)
	require.NotEqual(t, current.Fingerprint, changed.Fingerprint)
	// A job may contain another hook's signing key or a tailnet login.
	signing := strings.Repeat("ab", 32)
	_, err = db.Exec(`UPDATE sandbox_crons SET command=$1 WHERE id=1`,
		"sync --key 'DO_NOT_RETURN token' --authkey=tskey-auth-DO_NOT_RETURN "+signing)
	require.NoError(t, err)
	redacted := conflict(changed.Fingerprint)
	require.NotContains(t, redacted.Automations[0]["command"], signing)
	require.NotContains(t, redacted.Automations[0]["command"], "tskey-")
	require.Contains(t, redacted.Automations[0]["command"], "sync")
	place(strings.Repeat("a", 65), 400)
	require.Contains(t, place(redacted.Fingerprint, 200), `"revision":2`)
	duplicate := h.call(t, owner, "POST", path, `{"revision":2,"sandbox_id":"one-main","slug":"other","name":"Other"}`, 409)
	require.NotContains(t, duplicate, "automation_confirmation_required")
}

func TestPlacementRejectsManagedVolumes(t *testing.T) {
	h := hostingFixture(t)
	h.productionPool(t)
	db := h.store.DB
	pgscratch.MustExec(t, db, `DELETE FROM hosting_placements WHERE tenant_id='one' AND sandbox_id='one-main';
 INSERT INTO sandbox_volumes(id,tenant_id,name) VALUES('shared','one','Shared');
 INSERT INTO sandbox_volume_mounts(tenant_id,volume_id,sandbox_id,mount_path,read_only) VALUES
 ('one','shared','one-peer','/data',true),('one','shared','one-main','/data',false),
 ('two','shared','two-main','/data',false);
 UPDATE sandbox_instances SET config='{"storage_mounts":[{"type":"everstack-volume","bucket":"shared"}]}' WHERE id='one-spare';`)
	owner := hostingCallers[0].context(t.Context(), "one")
	p, err := h.store.Create(owner, "one", "user", "exclusive", "Exclusive")
	require.NoError(t, err)
	path := projectRoot + "/" + p.ID + "/environments/" + p.ProductionID + "/placements"
	place := func(want int) string {
		t.Helper()
		return h.call(t, owner, "POST", path, `{"sandbox_id":"one-main","name":"Web","slug":"web","revision":1}`, want)
	}
	require.Contains(t, place(409), "Production apps can't use volumes yet.")
	// Guest JSON decoding accepts field names independent of case.
	_, err = db.Exec(`UPDATE sandbox_instances SET config=jsonb_build_object('env_vars',jsonb_build_object(
 'SANDBOX_MOUNTS_JSON', jsonb_build_array(jsonb_build_object('Type','r2','Bucket',$1::text,'SubPath','volumes/shared/data'))::text))
 WHERE id='one-spare'`, volstore.BucketName("one"))
	require.NoError(t, err)
	require.Contains(t, place(409), "Production apps can't use volumes yet.")
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET config='{}' WHERE id='one-spare';
 INSERT INTO sandbox_volume_mounts(tenant_id,volume_id,sandbox_id,mount_path) VALUES ('one','shared','one-spare','/data')`)
	require.Contains(t, place(409), "Production apps can't use volumes yet.")
	pgscratch.MustExec(t, db, `DELETE FROM sandbox_volume_mounts WHERE sandbox_id='one-spare'`)
	require.Contains(t, place(409), "Production apps can't use volumes yet.")
	pgscratch.MustExec(t, db, `DELETE FROM sandbox_volume_mounts WHERE tenant_id='one'`)
	require.Contains(t, place(200), `"revision":2`)
}
