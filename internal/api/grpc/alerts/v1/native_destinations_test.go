package alerts

import (
	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	alertspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"strings"
	"testing"
)

func TestNativeDestinationRPC(t *testing.T) {
	s, store := newTestServer()
	cipher, err := encryption.NewCredentialCipher("v1", map[string]string{"v1": strings.Repeat("x", 40)}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	s.SetDestinationCipher(cipher)
	secret := "https://hooks.slack.com/services/T000/B000/secret"
	req := &alertspb.CreateNotificationTargetRequest{Name: "On call", TargetType: alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_SLACK, DestinationCredential: &secret}
	created, err := s.CreateNotificationTarget(tenantCtx(), connect.NewRequest(req))
	if err != nil {
		t.Fatal(err)
	}
	id := created.Msg.Target.Id
	stored := store.targets[id]
	if !stored.DestinationCiphertext.Valid || strings.Contains(stored.DestinationCiphertext.String, "secret") || stored.WebhookURL.Valid {
		t.Fatal("credential was not sealed")
	}
	got, err := s.GetNotificationTarget(tenantCtx(), connect.NewRequest(&alertspb.GetNotificationTargetRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(protojson.Format(got.Msg), "secret") || strings.Contains(protojson.Format(got.Msg), stored.DestinationCiphertext.String) {
		t.Fatal("credential returned on read")
	}
	s.evaluator = nil
	_, err = s.TestNotificationTarget(tenantCtx(), connect.NewRequest(&alertspb.TestNotificationTargetRequest{
		DraftType: &req.TargetType, DestinationCredential: &secret,
	}))
	if connect.CodeOf(err) != connect.CodeUnavailable || len(store.targets) != 1 {
		t.Fatal("draft test persisted or reported success without delivery", err)
	}
	invalid := "https://example.com/services/T/B/secret"
	req.DestinationCredential = &invalid
	if _, err := s.CreateNotificationTarget(tenantCtx(), connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeInvalidArgument || strings.Contains(err.Error(), invalid) {
		t.Fatal("wrong provider accepted or leaked")
	}
}
