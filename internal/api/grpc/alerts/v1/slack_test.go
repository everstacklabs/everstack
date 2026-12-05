package alerts

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"connectrpc.com/connect"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	alertspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1"
)

type slackTestStore struct {
	*targetStore
	states map[string][2]string
}

func (s *slackTestStore) BeginSlackAuthorization(_ context.Context, tenant, user, state string) error {
	s.states[state] = [2]string{tenant, user}
	return nil
}
func (s *slackTestStore) ConsumeSlackAuthorization(_ context.Context, tenant, user, state string) (bool, error) {
	if s.states[state] != [2]string{tenant, user} {
		return false, nil
	}
	delete(s.states, state)
	return true, nil
}

type tokenTransport func(*http.Request) (*http.Response, error)

func (f tokenTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSlackAuthorizationCreatesOnlyOneDestinationForTheInitiator(t *testing.T) {
	srv, base := newTestServer()
	store := &slackTestStore{base, map[string][2]string{}}
	srv.store = store
	cipher, err := encryption.NewCredentialCipher("v1", map[string]string{"v1": strings.Repeat("k", 40)}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	srv.SetDestinationCipher(cipher)
	const hook = "https://hooks.slack.com/services/T123/B123/token"
	const callback = "https://console.example.com/alert-slack-callback.html"
	exchanges := 0
	srv.slackApp = &slackDestinationApp{"app", "client-secret", callback, &http.Client{Transport: tokenTransport(func(r *http.Request) (*http.Response, error) {
		exchanges++
		client, secret, ok := r.BasicAuth()
		if !ok || client != "app" || secret != "client-secret" || r.URL.String() != "https://slack.com/api/oauth.v2.access" || r.FormValue("code") != "test-code" || r.FormValue("redirect_uri") != callback {
			t.Fatal("invalid token exchange")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"incoming_webhook":{"url":"` + hook + `"}}`))}, nil
	})}}
	ctx := signedIn("A")
	start, err := srv.GetSlackDestinationAuthorization(ctx, connect.NewRequest(&alertspb.GetSlackDestinationAuthorizationRequest{Begin: true}))
	if err != nil {
		t.Fatal(err)
	}
	auth, err := url.Parse(start.Msg.AuthorizationUrl)
	if err != nil || auth.Hostname() != "slack.com" || auth.Query().Get("scope") != "incoming-webhook" || auth.Query().Get("redirect_uri") != callback {
		t.Fatal("invalid authorization URL", err)
	}
	grant := &alertspb.SlackDestinationGrant{State: auth.Query().Get("state"), Code: "test-code"}
	request := connect.NewRequest(&alertspb.CreateNotificationTargetRequest{Name: "On call", TargetType: alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_SLACK, SlackGrant: grant})
	for _, other := range []context.Context{signedIn("B"), contextkeys.WithUserID(ctx, "another-user")} {
		if _, err := srv.CreateNotificationTarget(other, request); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatal("unbound grant", err)
		}
	}
	saved, err := srv.CreateNotificationTarget(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	row := base.targets[saved.Msg.Target.Id]
	plain, err := cipher.DecryptFor("A", row.DestinationReference(), row.DestinationCiphertext.String)
	if err != nil || plain != hook || saved.Msg.Target.WebhookUrl != nil {
		t.Fatal("webhook storage", err)
	}
	if _, err := srv.CreateNotificationTarget(ctx, request); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatal("replayed grant", err)
	}
	if exchanges != 1 || len(base.targets) != 1 {
		t.Fatal("duplicate exchange or target")
	}
}
