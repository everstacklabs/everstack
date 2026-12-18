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
	if store == nil {
		next.ServeHTTP(w, r)
		return
	}
	// Port upserts can retain a previous tenant_id. The exact sandbox ID,
	// never the hostname or mapping tenant, identifies the current owner.
	var live *sandbox.Instance
	if s.sandboxMgr != nil {
		live, _ = s.sandboxMgr.GetBySandboxID(mapping.SandboxID)
	}
	tenant := live.EffectiveTenantID()
	if tenant == "" {
		// The gateway serving this connection may not run the machine.
		// Resolve only its ID, without reading config or Hosting state.
		db := store.DB
		if s.sandboxMgr != nil && s.sandboxMgr.DB() != nil {
			db = s.sandboxMgr.DB()
		}
		if db == nil {
			productionHTTPDenied(w, sandbox.ErrProductionUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		err := db.GetContext(ctx, &tenant, `SELECT COALESCE(NULLIF(instance_id,''),tenant_id) FROM sandbox_instances WHERE id=$1`, mapping.SandboxID)
		cancel()
		if !errors.Is(err, sql.ErrNoRows) && productionHTTPDenied(w, err) {
			return
		}
	}
	if store.For(tenant) == nil {
		next.ServeHTTP(w, r)
		return
	}
	if store.DB == nil {
		productionHTTPDenied(w, sandbox.ErrProductionUnavailable)
		return
	}
	lookup, stop := context.WithTimeout(r.Context(), 3*time.Second)
	var interactive bool
	err := store.DB.QueryRowContext(lookup, `SELECT COALESCE(
 (jsonb_typeof(config->'browser_sidecar')='object' AND $2::text IN (
   COALESCE(NULLIF(config#>>'{browser_sidecar,stream_port}','0'),'6080'),
   COALESCE(NULLIF(config#>>'{browser_sidecar,cdp_port}','0'),'9222')))
 OR ($2='6080' AND (config->>'computer_use'='true' OR config#>>'{env_vars,SANDBOX_COMPUTER_USE}'='1')),false)
FROM sandbox_instances WHERE id=$1 AND COALESCE(NULLIF(instance_id,''),tenant_id)=$3`, mapping.SandboxID, strconv.Itoa(mapping.Port), tenant).Scan(&interactive)
	stop()
	if errors.Is(err, sql.ErrNoRows) {
		err = projects.ErrNotFound
	}
	if productionHTTPDenied(w, err) {
		return
	}
	// The browser route exposes the live sidecar, which may have a newer
	// port than the last persisted config. Check both for the same instance.
	if !interactive && live != nil && live.EffectiveTenantID() == tenant {
		if b := live.Config.BrowserSidecar; b != nil {
			interactive = mapping.Port == cmp.Or(b.StreamPort, 6080) || mapping.Port == cmp.Or(b.CDPPort, 9222)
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
