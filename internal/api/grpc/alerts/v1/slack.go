package alerts

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/alerts"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	alertspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1/alertsconnect"
)

type slackStates interface {
	BeginSlackAuthorization(context.Context, string, string, string) error
	ConsumeSlackAuthorization(context.Context, string, string, string) (bool, error)
}

type slackDestinationApp struct {
	clientID, secret, redirect string
	client                     *http.Client
}

func configuredSlackDestinationApp() *slackDestinationApp {
	id, secret, redirect := os.Getenv("EVS_SLACK_CLIENT_ID"), os.Getenv("EVS_SLACK_CLIENT_SECRET"), os.Getenv("EVS_SLACK_REDIRECT_URI")
	u, err := url.Parse(redirect)
	if id == "" || secret == "" || err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !strings.HasSuffix(u.Path, "/alert-slack-callback.html") {
		return nil
	}
	return &slackDestinationApp{id, secret, redirect, &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (a *slackDestinationApp) signature(tenant, user, nonce string) string {
	mac := hmac.New(sha256.New, []byte(a.secret))
	_, _ = mac.Write([]byte("alert-slack-state\x00" + tenant + "\x00" + user + "\x00" + nonce))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) GetSlackDestinationAuthorization(ctx context.Context, req *connect.Request[alertspb.GetSlackDestinationAuthorizationRequest]) (*connect.Response[alertspb.GetSlackDestinationAuthorizationResponse], error) {
	tenant, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceGetSlackDestinationAuthorizationProcedure); err != nil {
		return nil, err
	}
	user := contextkeys.GetAuthenticatedUserID(ctx)
	states, ok := s.store.(slackStates)
	available := s.slackApp != nil && ok && user != ""
	result := &alertspb.GetSlackDestinationAuthorizationResponse{Available: available}
	if !req.Msg.Begin || !available {
		return connect.NewResponse(result), nil
	}
	if err := alerts.CheckTargetType(ctx, tenant, "slack"); err != nil {
		return nil, targetPolicyError(err)
	}
	nonce := rand.Text()
	state := nonce + "." + s.slackApp.signature(tenant, user, nonce)
	if err := states.BeginSlackAuthorization(ctx, tenant, user, state); err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("could not start Slack authorization"))
	}
	q := url.Values{"scope": {"incoming-webhook"}, "client_id": {s.slackApp.clientID}, "redirect_uri": {s.slackApp.redirect}, "state": {state}}
	result.AuthorizationUrl = "https://slack.com/oauth/v2/authorize?" + q.Encode()
	return connect.NewResponse(result), nil
}

func (s *Server) slackWebhook(ctx context.Context, tenant string, grant *alertspb.SlackDestinationGrant) (string, error) {
	invalid := connect.NewError(connect.CodeInvalidArgument, errors.New("Slack authorization expired or invalid. Connect Slack again."))
	states, ok := s.store.(slackStates)
	user := contextkeys.GetAuthenticatedUserID(ctx)
	app := s.slackApp
	nonce, sig, hasSig := strings.Cut(grant.State, ".")
	if app == nil || !ok || user == "" || grant.Code == "" || len(grant.Code) > 4096 || len(grant.State) > 256 || !hasSig || !hmac.Equal([]byte(sig), []byte(app.signature(tenant, user, nonce))) {
		return "", invalid
	}
	consumed, err := states.ConsumeSlackAuthorization(ctx, tenant, user, grant.State)
	if err != nil {
		return "", connect.NewError(connect.CodeUnavailable, errors.New("Slack authorization storage unavailable"))
	}
	if !consumed {
		return "", invalid
	}
	form := url.Values{"code": {grant.Code}, "redirect_uri": {app.redirect}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://slack.com/api/oauth.v2.access", strings.NewReader(form.Encode()))
	if err != nil {
		return "", invalid
	}
	req.SetBasicAuth(app.clientID, app.secret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := app.client.Do(req)
	if err != nil {
		return "", connect.NewError(connect.CodeUnavailable, errors.New("Slack could not be reached. Connect Slack again."))
	}
	defer res.Body.Close()
	var token struct {
		OK      bool `json:"ok"`
		Webhook struct {
			URL string `json:"url"`
		} `json:"incoming_webhook"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&token) != nil || !token.OK || alerts.ValidateDestinationCredential("slack", token.Webhook.URL) != nil {
		return "", invalid
	}
	return token.Webhook.URL, nil
}
