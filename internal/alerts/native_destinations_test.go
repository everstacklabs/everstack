package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

func TestNativeDestinationDelivery(t *testing.T) {
	cipher, err := encryption.NewCredentialCipher("v1", map[string]string{"v1": strings.Repeat("k", 40)}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ kind, credential, field string }{
		{"slack", "https://hooks.slack.com/services/T/B/secret", "blocks"},
		{"discord", "https://discord.com/api/webhooks/123/token", "content"},
		{"teams", "https://example.environment.api.powerplatform.com:443/powerautomate/automations/direct/workflows/a/triggers/manual/paths/invoke?sig=x", "attachments"},
		{"google_chat", "https://chat.googleapis.com/v1/spaces/A/messages?key=k&token=t", "text"},
		{"pagerduty", strings.Repeat("p", 32), "dedup_key"},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			target := &NotificationTargetRecord{ID: uuid.NewString(), TenantID: "A", TargetType: tc.kind}
			sealed, err := cipher.EncryptFor("A", target.DestinationReference(), tc.credential)
			if err != nil {
				t.Fatal(err)
			}
			target.DestinationCiphertext = sql.NullString{String: sealed, Valid: true}
			rule := &AlertRuleRecord{ID: uuid.NewString(), TenantID: "A", Name: "Worker errors", Severity: "warning"}
			var received []map[string]any
			router := NewNotificationRouter(nil, nil, "")
			router.SetDestinationCipher(cipher)
			router.httpClient.Transport = policyTransport(func(r *http.Request) (*http.Response, error) {
				url := tc.credential
				if tc.kind == "pagerduty" {
					url = "https://events.pagerduty.com/v2/enqueue"
				}
				if r.URL.String() != url || r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
					t.Fatal("unexpected delivery request")
				}
				var msg map[string]any
				if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
					t.Fatal(err)
				}
				if msg[tc.field] == nil {
					t.Fatalf("missing %s", tc.field)
				}
				received = append(received, msg)
				return &http.Response{StatusCode: 202, Body: io.NopCloser(strings.NewReader(""))}, nil
			})
			ctx := context.Background()
			if err := router.sendFiring(ctx, target, rule, 2, rule.ID); err != nil {
				t.Fatal(err)
			}
			if err := router.sendResolved(ctx, target, rule); err != nil {
				t.Fatal(err)
			}
			if err := router.SendTestNotification(ctx, target); err != nil {
				t.Fatal(err)
			}
			if tc.kind == "pagerduty" {
				if len(received) != 4 || received[0]["event_action"] != "trigger" || received[1]["event_action"] != "resolve" || received[0]["dedup_key"] != received[1]["dedup_key"] || received[2]["dedup_key"] == received[0]["dedup_key"] || received[2]["dedup_key"] != received[3]["dedup_key"] {
					t.Fatal("incorrect incident lifecycle")
				}
			} else if len(received) != 3 {
				t.Fatalf("got %d deliveries", len(received))
			}
			target.TenantID = "B"
			if err := router.SendTestNotification(ctx, target); err == nil {
				t.Fatal("wrong tenant decrypted credential")
			}
		})
	}
}

func TestNativeDestinationCredentialStorage(t *testing.T) {
	db := testSchema(t, true)
	store := NewPostgresStore(db)
	ctx := context.Background()
	target := &NotificationTargetRecord{ID: uuid.NewString(), TenantID: "A", Name: "Operations", TargetType: "slack", WebhookHeaders: []byte("{}"), EmailAddresses: pq.StringArray{}, MinSeverity: "warning", Enabled: true, DestinationCiphertext: sql.NullString{Valid: true, String: "sealed-one"}}
	if err := store.CreateNotificationTarget(ctx, target); err != nil {
		t.Fatal(err)
	}
	// A pre-native gateway may try to save an unknown kind as an agent channel.
	if _, err := db.Exec("UPDATE alert_notification_targets SET target_type='channel' WHERE id=$1", target.ID); err == nil {
		t.Fatal("legacy edit overwrote native destination type")
	}
	stale, err := store.GetNotificationTarget(ctx, target.ID, "A")
	if err != nil || stale == nil {
		t.Fatal(err)
	}
	target.DestinationCiphertext.String = "sealed-two"
	if err := store.UpdateNotificationTarget(ctx, target); err != nil {
		t.Fatal(err)
	}
	stale.Name = "Renamed"
	stale.DestinationCiphertext = sql.NullString{}
	if err := store.UpdateNotificationTarget(ctx, stale); err != nil {
		t.Fatal(err)
	}
	read, err := store.GetNotificationTarget(ctx, target.ID, "A")
	if err != nil || read == nil || read.DestinationCiphertext.String != "sealed-two" || read.Name != "Renamed" {
		t.Fatal("lost credential rotation or metadata edit", err)
	}
	ruleID := insertRule(t, db, "A", "test")
	if _, err := db.Exec("INSERT INTO alert_rule_targets(alert_rule_id,target_id) VALUES($1,$2)", ruleID, target.ID); err != nil {
		t.Fatal(err)
	}
	routed, err := store.GetTargetsForRule(ctx, ruleID, "A")
	if err != nil || len(routed) != 1 || routed[0].DestinationCiphertext.String != "sealed-two" {
		t.Fatal("delivery lookup", err)
	}
	if foreign, err := store.GetNotificationTarget(ctx, target.ID, "B"); err != nil || foreign != nil {
		t.Fatal("tenant lookup", err)
	}
	if err := store.DeleteNotificationTarget(ctx, target.ID, "A"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateNotificationTarget(ctx, stale); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("updating deleted destination reported success", err)
	}
	var count int
	if err := db.Get(&count, "SELECT count(*) FROM alert_destination_credentials"); err != nil || count != 0 {
		t.Fatal("orphan credential", err)
	}
}

func TestIncidentTransitionsSurviveFailedDelivery(t *testing.T) {
	db := testSchema(t, true)
	ctx := context.Background()
	store := NewPostgresStore(db)
	cipher, err := encryption.NewCredentialCipher("v1", map[string]string{"v1": strings.Repeat("k", 40)}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	target := &NotificationTargetRecord{ID: uuid.NewString(), TenantID: "A", Name: "Pager", TargetType: "pagerduty", MinSeverity: "warning", Enabled: true, WebhookHeaders: []byte("{}"), EmailAddresses: pq.StringArray{}}
	sealed, err := cipher.EncryptFor("A", target.DestinationReference(), strings.Repeat("p", 32))
	if err != nil {
		t.Fatal(err)
	}
	target.DestinationCiphertext = sql.NullString{String: sealed, Valid: true}
	if err := store.CreateNotificationTarget(ctx, target); err != nil {
		t.Fatal(err)
	}
	ruleID := insertRule(t, db, "A", "metric")
	if _, err := db.Exec("INSERT INTO alert_rule_targets(alert_rule_id,target_id) VALUES($1,$2)", ruleID, target.ID); err != nil {
		t.Fatal(err)
	}
	eventID := uuid.NewString()
	if _, err := db.Exec("INSERT INTO alert_events(id,tenant_id,alert_rule_id,status,metric_value,threshold) VALUES($1,'A',$2,'firing',2,1)", eventID, ruleID); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.AcknowledgeEvent(ctx, eventID, "A", "operator"); !ok || err != nil {
		t.Fatal(err)
	}
	ack, err := store.claimIncidentTransition(ctx)
	if err != nil || ack == nil || ack.Action != "acknowledge" {
		t.Fatal("acknowledgement was not queued", err)
	}
	router := NewNotificationRouter(store, nil, "")
	router.SetDestinationCipher(cipher)
	status := 503
	router.httpClient.Transport = policyTransport(func(req *http.Request) (*http.Response, error) {
		var payload map[string]any
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload["dedup_key"] != "everstack:"+target.ID+":"+eventID {
			t.Fatal("wrong incident")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if err := deliverIncidentTransition(ctx, store, router, nil, ack); err == nil {
		t.Fatal("provider failure was ignored")
	}
	if _, err := db.Exec("UPDATE alert_incident_transitions SET next_attempt_at=now()"); err != nil {
		t.Fatal(err)
	}
	retry, err := store.claimIncidentTransition(ctx)
	if err != nil || retry == nil || *retry != *ack {
		t.Fatal("failed acknowledgement not retried", err)
	}
	if ok, err := store.ResolveEvent(ctx, eventID, "A"); !ok || err != nil {
		t.Fatal(err)
	}
	status = 202
	if err := deliverIncidentTransition(ctx, store, router, nil, retry); err != nil {
		t.Fatal(err)
	}
	resolve, err := store.claimIncidentTransition(ctx)
	if err != nil || resolve == nil || resolve.Action != "resolve" {
		t.Fatal("newer resolution was lost", err)
	}
	if err := deliverIncidentTransition(ctx, store, router, nil, resolve); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.Get(&count, "SELECT count(*) FROM alert_incident_transitions"); err != nil || count != 0 {
		t.Fatal("successful resolution still pending", err)
	}
}

func TestSlackAuthorizationConsumption_Postgres(t *testing.T) {
	db := testSchema(t, true)
	store := NewPostgresStore(db)
	ctx := context.Background()
	if err := store.BeginSlackAuthorization(ctx, "A", "user", "nonce"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tenant, user string
		want         bool
	}{{"B", "user", false}, {"A", "other", false}, {"A", "user", true}, {"A", "user", false}} {
		got, err := store.ConsumeSlackAuthorization(ctx, tc.tenant, tc.user, "nonce")
		if err != nil || got != tc.want {
			t.Fatal("state consumption mismatch", err)
		}
	}
	if err := store.BeginSlackAuthorization(ctx, "A", "user", "expired"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE alert_slack_authorizations SET expires_at=now()-interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	if got, err := store.ConsumeSlackAuthorization(ctx, "A", "user", "expired"); err != nil || got {
		t.Fatal("expired grant was consumed", err)
	}
}
