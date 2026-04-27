package transport

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/jtiseen"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/hkdf"
)

// instanceExchangeSeen tracks single-use of instance-exchange JWTs by jti
// within their exp window. Process-local — fine for this single-replica
// per-instance backend. Without this, an intercepted redirect URL is
// replayable inside the 60s exp window.
var instanceExchangeSeen = jtiseen.New()

func (h *SelfHostedAuthHandler) handleCloudSignIn(w http.ResponseWriter, r *http.Request) {
	cloudURL := os.Getenv("EVS_CLOUD_URL")
	if cloudURL == "" {
		logger.Error("auth: /api/auth/signin called but EVS_CLOUD_URL not set")
		http.Error(w, `{"error":"cloud URL not configured"}`, http.StatusInternalServerError)
		return
	}

	instanceOrigin := instanceOriginFromRequest(r)
	if instanceOrigin == "" {
		http.Redirect(w, r, cloudURL+"/login", http.StatusFound)
		return
	}

	target := cloudURL + "/login?returnUrl=" + url.QueryEscape(instanceOrigin)
	http.Redirect(w, r, target, http.StatusFound)
}

func (h *SelfHostedAuthHandler) handleTokenExchange(w http.ResponseWriter, r *http.Request) {
	tokenStr := r.URL.Query().Get("token")
	if tokenStr == "" {
		http.Redirect(w, r, "/login?error=missing_token", http.StatusFound)
		return
	}

	masterKeyB64 := os.Getenv("EVS_M2M_SIGNING_KEY")
	if masterKeyB64 == "" {
		logger.Error("auth: exchange requested but EVS_M2M_SIGNING_KEY not set")
		http.Redirect(w, r, "/login?error=config_error", http.StatusFound)
		return
	}

	masterKey, err := base64.StdEncoding.DecodeString(masterKeyB64)
	if err != nil {
		logger.WithError(err).Error("auth: failed to decode m2m signing key")
		http.Redirect(w, r, "/login?error=config_error", http.StatusFound)
		return
	}
	signingKey := deriveInstanceTokenKey(masterKey)

	parsed, err := jwt.Parse(tokenStr, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return signingKey, nil
	},
		jwt.WithAudience("everstack-instance-exchange"),
		// Reject tokens with no exp claim, and tokens whose exp has passed.
		// Without this, a leaked instance-exchange token would be replayable
		// indefinitely. Mint side sets exp=now+60s; this enforces it.
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
	)
	if err != nil {
		logger.WithError(err).Warn("auth: instance token validation failed")
		http.Redirect(w, r, "/login?error=invalid_token", http.StatusFound)
		return
	}

	claims, ok := parsed.Claims.(jwt.MapClaims)
	if !ok || !parsed.Valid {
		http.Redirect(w, r, "/login?error=invalid_token", http.StatusFound)
		return
	}

	// Single-use enforcement via jti. Closes the in-window-replay gap left
	// by exp alone — even within the 60s exp window, the token can only
	// redeem once. Without this, an attacker who intercepts the redirect
	// URL within the exp window can re-trigger a session.
	jti, _ := claims["jti"].(string)
	var exp time.Time
	if expF, ok := claims["exp"].(float64); ok {
		exp = time.Unix(int64(expF), 0)
	}
	if !instanceExchangeSeen.CheckAndMark(jti, exp) {
		logger.Warnf("auth: instance token replay rejected (jti=%s)", jti)
		http.Redirect(w, r, "/login?error=token_replayed", http.StatusFound)
		return
	}

	externalID, _ := claims["external_id"].(string)
	email, _ := claims["email"].(string)
	if externalID == "" || email == "" {
		http.Redirect(w, r, "/login?error=invalid_token_claims", http.StatusFound)
		return
	}

	var name *string
	if v, ok := claims["name"].(string); ok && v != "" {
		name = &v
	}
	var avatarURL *string
	if v, ok := claims["avatar_url"].(string); ok && v != "" {
		avatarURL = &v
	}

	user, _, err := h.selfHostedSvc.GetOrCreateUser(r.Context(), externalID, email, name, avatarURL)
	if err != nil {
		http.Redirect(w, r, "/login?error=user_error", http.StatusFound)
		return
	}

	ipAddress := getClientIP(r.Header)
	userAgent := r.UserAgent()
	session, err := h.selfHostedSvc.CreateSession(r.Context(), user.ID, &ipAddress, &userAgent)
	if err != nil {
		logger.WithError(err).Error("auth: exchange - failed to create session")
		http.Redirect(w, r, "/login?error=session_error", http.StatusFound)
		return
	}

	orgID, _ := claims["organization_id"].(string)
	orgSlug, _ := claims["organization_slug"].(string)
	workspaceID, _ := claims["workspace_id"].(string)
	workspaceSlug, _ := claims["workspace_slug"].(string)
	instanceURL, _ := claims["instance_url"].(string)
	if err := h.selfHostedSvc.SetCloudManaged(r.Context(), orgID, orgSlug, workspaceID, workspaceSlug, instanceURL); err != nil {
		logger.WithError(err).Warn("auth: failed to persist cloud-managed auth mode")
	}

	h.selfHostedSvc.SetSessionCookieForRequest(w, r, session)
	logger.Infof("auth: exchange - user %s authenticated on instance via cloud token", user.Email)
	http.Redirect(w, r, "/", http.StatusFound)
}

func instanceOriginFromRequest(r *http.Request) string {
	if fwdHost := r.Header.Get("X-Forwarded-Host"); fwdHost != "" {
		proto := r.Header.Get("X-Forwarded-Proto")
		if proto == "" {
			proto = "http"
		}
		return proto + "://" + fwdHost
	}
	if r.Host == "" {
		return ""
	}
	proto := "http"
	if r.TLS != nil {
		proto = "https"
	}
	return proto + "://" + r.Host
}

func deriveInstanceTokenKey(masterKey []byte) []byte {
	h := hkdf.New(sha256.New, masterKey, nil, []byte("everstack-m2m-client-instance-token"))
	key := make([]byte, 32)
	if _, err := h.Read(key); err != nil {
		panic(fmt.Sprintf("failed to derive instance token key: %v", err))
	}
	return key
}
