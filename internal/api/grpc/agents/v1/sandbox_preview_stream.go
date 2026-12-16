package v1

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

// The browser relay exposes a mapping that also works over the preview
// proxy. A signed preview URL is not proof of a user's production rights.
// Only guard configured control ports, never arbitrary app WebSockets.
func (s *Server) GuardPreviewStream(w http.ResponseWriter, r *http.Request, mapping *sandbox.PortMapping, next http.Handler) {
	store := s.productionProjects()
	// Only the server-side port lookup or the resolved live machine sets
	// EffectiveInstanceID. Unknown mappings must still prove ownership below.
	if store == nil || (mapping.EffectiveInstanceID != "" && store.For(mapping.EffectiveInstanceID) == nil) {
		next.ServeHTTP(w, r)
		return
	}
	if store.DB == nil {
		productionHTTPDenied(w, sandbox.ErrProductionUnavailable)
		return
	}
	// Legacy mappings carry the machine's tenant_id. Always check the
	// effective instance from that same row, never the preview hostname.
	lookup, stop := context.WithTimeout(r.Context(), 3*time.Second)
	var tenant string
	var interactive bool
	err := store.DB.QueryRowContext(lookup, `SELECT COALESCE(NULLIF(instance_id,''),tenant_id), COALESCE(
 (jsonb_typeof(config->'browser_sidecar')='object' AND $3::text IN (
   COALESCE(NULLIF(config#>>'{browser_sidecar,stream_port}','0'),'6080'),
   COALESCE(NULLIF(config#>>'{browser_sidecar,cdp_port}','0'),'9222')))
 OR ($3='6080' AND (config->>'computer_use'='true' OR config#>>'{env_vars,SANDBOX_COMPUTER_USE}'='1')),false)
FROM sandbox_instances WHERE id=$1 AND (tenant_id=$2 OR instance_id=$2)`, mapping.SandboxID, mapping.TenantID, strconv.Itoa(mapping.Port)).Scan(&tenant, &interactive)
	stop()
	if errors.Is(err, sql.ErrNoRows) {
		err = projects.ErrNotFound
	}
	if productionHTTPDenied(w, err) {
		return
	}
	// The browser route exposes the live sidecar, which may have a newer
	// port than the last persisted config. Check both for the same instance.
	if store.For(tenant) == nil {
		next.ServeHTTP(w, r)
		return
	}
	if !interactive && s.sandboxMgr != nil {
		inst, ok := s.sandboxMgr.GetBySandboxID(mapping.SandboxID)
		if ok && (sandbox.TenantInstanceScope{TenantID: tenant}).MatchesInstance(inst) {
			if b := inst.Config.BrowserSidecar; b != nil {
				interactive = mapping.Port == cmp.Or(b.StreamPort, 6080) || mapping.Port == cmp.Or(b.CDPPort, 9222)
			}
		}
	}
	if !interactive {
		next.ServeHTTP(w, r)
		return
	}
	review := s.newStreamReview(r, tenant, mapping.SandboxID, mapping.SessionID, false)
	if productionHTTPDenied(w, review.check()) {
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	s.watchStream(ctx, cancel, review, nil)
	next.ServeHTTP(w, r.WithContext(ctx))
}
