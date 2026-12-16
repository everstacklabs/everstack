package v1

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

var errStreamSession = errors.New("Could not verify your session for production access. Sign in again.")

// A standalone gateway may use its primary database for both policy and
// cookies. Never substitute it for a missing managed authorization pool.
func (s *Server) localStream(ctx context.Context, store *projects.Store) bool {
	return s.entryAuthorizationDB == nil || (s.entryAuthorizationDB == store.DB && !entryaccess.Managed(ctx))
}

type streamReview struct {
	check func() error
	state sandbox.ConnectionReview
}

func (s *Server) streamInterval() time.Duration {
	if s.ProductionRecheckInterval > 0 {
		return s.ProductionRecheckInterval
	}
	return sandbox.ProductionRecheckInterval
}

// Keep the verified identity and cookie-origin decision from admission.
// Never replay a signature or trust a role supplied by the WebSocket client.
func (s *Server) newStreamReview(r *http.Request, tenant, id, session string, signed bool) *streamReview {
	store := s.productionProjects().For(tenant)
	if store == nil {
		return nil
	}
	base := context.WithoutCancel(productionHTTPContext(r))
	original, known := entryaccess.RequestDecision(base)
	login, cli := deviceauth.VerifiedLogin(base, tenant)
	return &streamReview{check: func() error {
		ctx, cancel := context.WithTimeout(base, 5*time.Second)
		defer cancel()
		// Unprotected sessions need only the machine check. A protected one
		// requires current rights for this connection's own principal.
		err := s.checkSelectedMachine(projects.DenyProductionWrite(ctx), tenant, id, session, false)
		if err == nil {
			return nil
		}
		if errors.Is(err, projects.ErrNotFound) {
			return projects.ErrForbidden
		}
		if !errors.Is(err, projects.ErrForbidden) {
			return sandbox.ErrProductionUnavailable
		}
		if !known || !contextkeys.IsDashboardUser(ctx) || original.InstanceID != tenant {
			return projects.ErrForbidden
		}
		db := s.entryAuthorizationDB
		if s.localStream(ctx, store) {
			if entryaccess.Managed(ctx) || store.DB == nil {
				return sandbox.ErrProductionUnavailable
			}
			db = store.DB
			ctx = entryaccess.ForRecheck(ctx)
			if !signed && !cli {
				if err := sessionlive.Recheck(ctx, db, original.UserID); err != nil {
					if sessionlive.IsRejected(err) {
						return errStreamSession
					}
					return sandbox.ErrProductionUnavailable
				}
			}
		}
		target := entryaccess.Target{InstanceID: tenant, OrganizationID: original.OrgID}
		var d entryaccess.Decision
		switch {
		case signed:
			d = s.sshKeyStore.EntryDecision(ctx, db, original.UserID, tenant, "ssh_shell_signature")
		case cli:
			if login.UserID != original.UserID || (original.OrgID != "" && login.OrganizationID != original.OrgID) || !time.Now().Before(login.ExpiresAt) {
				return projects.ErrForbidden
			}
			revoked, err := deviceauth.CredentialsRevoked(ctx, db, login.UserID, login.IssuedAt)
			if err != nil {
				return sandbox.ErrProductionUnavailable
			}
			if revoked {
				return projects.ErrForbidden
			}
			d = entryaccess.Decide(ctx, db, login.UserID, target, "openai_bearer")
		case contextkeys.CloudUserIDFromContext(ctx) == original.UserID:
			d = entryaccess.Decide(ctx, db, original.UserID, target, "gateway_cookie")
		default:
			d = entryaccess.DecideLocalUser(ctx, db, store.DB, original.UserID, target, "http_cookie")
		}
		if d.Mode == entryaccess.Off && !d.Unavailable {
			return errStreamSession
		}
		d, err = d.RequireVerified(ctx, tenant)
		if errors.Is(err, entryaccess.ErrPolicyUnavailable) {
			return sandbox.ErrProductionUnavailable
		}
		if err != nil || d.UserID != original.UserID ||
			(original.PlatformUserID != "" && original.PlatformUserID != d.PlatformUserID) {
			return projects.ErrForbidden
		}
		ctx = entryaccess.WithDecision(ctx, d)

		err = s.checkSelectedMachine(ctx, tenant, id, session, false)
		if errors.Is(err, projects.ErrNotFound) {
			return projects.ErrForbidden
		}
		if err != nil && !errors.Is(err, projects.ErrForbidden) {
			return sandbox.ErrProductionUnavailable
		}
		return err
	}}
}

func (r *streamReview) keep(conn *websocket.Conn) bool {
	if r == nil {
		return true
	}
	err := r.check()
	if r.state.Keep(err, sandbox.ErrProductionUnavailable) {
		return true
	}
	if conn == nil { // The preview proxy owns both ends of its raw upgrade.
		return false
	}
	if errors.Is(err, sandbox.ErrProductionUnavailable) {
		_ = conn.Close(websocket.StatusInternalError, "Could not verify production access.")
	} else {
		_ = conn.Close(websocket.StatusPolicyViolation, "Production access required.")
	}
	return false
}

func (s *Server) watchStream(ctx context.Context, cancel context.CancelFunc, review *streamReview, clientConn *websocket.Conn) {
	if review != nil {
		go func() {
			ticker := time.NewTicker(s.streamInterval())
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if !review.keep(clientConn) {
						cancel()
						return
					}
				}
			}
		}()
	}
}
