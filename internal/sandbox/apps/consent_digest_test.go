package apps

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Keep the pre-composer pushDigest body as the independent v1 oracle.
func legacyPushDigest(c spec, keep bool, version string, services []string) string {
	fields := struct {
		Build, Start, Health, Version string
		Keep                          bool
		Machines                      []machine
		Minimum, RPM                  int
		Services                      []string
	}{c.Build, c.Start, c.Health, version, keep, c.Machines, c.Minimum, c.RPM, services}
	data, _ := json.Marshal(fields)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestPushDigestLegacyBytes(t *testing.T) {
	for _, cfg := range []spec{
		{},
		{Machines: []machine{}},
		{Source: Source{Start: "npm start", Build: "npm ci && npm run build", Minimum: 1, RPM: 600}, Health: "/ready",
			Machines: []machine{{ID: "main", Incarnation: "inc-main"}, {ID: "peer", Incarnation: "inc-peer"}}},
		{Source: Source{Build: "<编译> & printf \"🌎\"", Start: "echo café", Minimum: 2, RPM: 10}, Health: "/健康", Machines: []machine{{ID: "世界", Incarnation: "a&b"}}},
	} {
		for _, services := range [][]string{nil, {}, {"cache", "db"}, {"db", "cache"}, {"数据库", "<redis>"}} {
			for _, keep := range []bool{false, true} {
				for _, version := range []string{"", "version", "v1<&>"} {
					require.Equal(t, legacyPushDigest(cfg, keep, version, services), pushDigest(cfg, keep, version, services))
				}
			}
		}
	}
}

func TestPGPushConsentVersionFence(t *testing.T) {
	f := newPushFixture(t)
	saved := f.enable(t)
	ctx := t.Context()
	a, err := loadPushApp(ctx, f.DB, f.tenant, f.id, false)
	require.NoError(t, err)
	rule, err := loadPushRule(ctx, f.DB, f.tenant, a.Label, false)
	require.NoError(t, err)
	require.False(t, rule.DigestVersion.Valid)
	require.True(t, rule.matchesSettings(a))
	require.Equal(t, saved.Digest, a.Digest)
	for _, version := range []int{0, 1, 2, 3, 4} {
		_, err = f.DB.Exec("UPDATE hosting_push_rules SET settings_digest_version=$1 WHERE tenant_id=$2 AND app_label=$3", version, f.tenant, a.Label)
		if version == 0 || version == 4 {
			require.ErrorContains(t, err, "23514")
			continue
		}
		require.NoError(t, err)
		rule, err = loadPushRule(ctx, f.DB, f.tenant, a.Label, false)
		require.NoError(t, err)
		require.Equal(t, version == 1, rule.matchesSettings(a))
	}
	_, err = f.PutPushSettings(f.ctx, f.tenant, f.id, pushChange(saved))
	require.ErrorIs(t, err, ErrPushConflict, "a v1 writer must not overwrite a newer profile")
}

func TestPGPushConsentRequiresReviewedCandidate(t *testing.T) {
	for _, marker := range []string{`{"requires":["build_settings"],"build_settings":{}}`, `{"build_settings":{}}`, `{"build_settings":null}`} {
		t.Run(marker, func(t *testing.T) {
			checkPendingPushConsent(t, marker)
		})
	}
}

func TestPGPushConsentRejectsOptionalLiveSettings(t *testing.T) {
	f := newPushFixture(t)
	before, err := f.GetPushSettings(f.ctx, f.tenant, f.id)
	require.NoError(t, err)
	_, err = f.DB.Exec(`UPDATE sandbox_app_releases SET spec=spec||'{"build_settings":{}}'::jsonb WHERE id=$1`, before.Active)
	require.NoError(t, err)
	_, err = f.PutPushSettings(f.ctx, f.tenant, f.id, pushChange(before))
	require.ErrorIs(t, err, ErrPushConflict)
}

func checkPendingPushConsent(t *testing.T, marker string) {
	f := newPushFixture(t)
	g := f.runtime()
	saved := f.enable(t)
	key := f.admit(t, strings.Repeat("d", 40))
	// A newer gateway can read the object. The existing v1 consent still
	// covers only the flat projection, so it cannot authorize this change.
	_, err := f.DB.Exec(`UPDATE sandbox_app_releases r SET spec=spec||$3::jsonb
 FROM sandbox_apps a WHERE a.tenant_id=$1 AND a.label=r.app_label AND a.pending_release=r.id AND r.id=$2`, f.tenant, key, marker)
	require.NoError(t, err)
	reader := *f.Service
	reader.SpecKeys = SpecKeys{}
	if strings.Contains(marker, "requires") {
		reader.SpecKeys.Register("build_settings", SpecKey{Owner: "settings", Validate: func(json.RawMessage, SpecView) error { return nil }})
	}
	f.Service = &reader
	before := len(g.calls)
	f.process(t.Context(), f.claimPush(t))
	require.Equal(t, pushDrift, f.lastEvent(t, key).Reason)
	require.Len(t, g.calls, before)
	require.Equal(t, saved.Active, f.status(t).Active)
	require.Empty(t, f.status(t).Pending)
}
