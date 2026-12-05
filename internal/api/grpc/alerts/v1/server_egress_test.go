package alerts

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/alerts"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/providers/httpclient"
	alertspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1"
)

// targetStore holds notification targets in memory; every other AlertStore
// method is unused here and panics through the nil embedded interface.
type targetStore struct {
	alerts.AlertStore
	targets map[string]*alerts.NotificationTargetRecord
}

func (s *targetStore) CreateNotificationTarget(_ context.Context, t *alerts.NotificationTargetRecord) error {
	s.targets[t.ID] = t
	return nil
}

func (s *targetStore) GetNotificationTarget(_ context.Context, id, tenantID string) (*alerts.NotificationTargetRecord, error) {
	if t, ok := s.targets[id]; ok && t.TenantID == tenantID {
		return t, nil
	}
	return nil, nil
}

func (s *targetStore) UpdateNotificationTarget(_ context.Context, t *alerts.NotificationTargetRecord) error {
	s.targets[t.ID] = t
	return nil
}

const tenant = "tenant-1"

func newTestServer() (*Server, *targetStore) {
	store := &targetStore{targets: map[string]*alerts.NotificationTargetRecord{}}
	router := alerts.NewNotificationRouter(store, nil, "")
	return CreateServer(context.Background(), store, alerts.NewEvaluator(store, nil, router)), store
}

func tenantCtx() context.Context {
	return contextkeys.WithTenantID(context.Background(), tenant)
}

func strPtr(s string) *string { return &s }

func TestNotificationTargetWebhookURLValidatedOnSave(t *testing.T) {
	invalid := []string{
		"ftp://hooks.customer.example/",
		"https:///nohost",
		"hooks.customer.example/no-scheme",
	}
	managedOnly := []string{
		"https://user:pw@hooks.customer.example/",

		"http://127.0.0.1:8080/hook",
		"http://10.43.0.1/hook",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]/hook",
		"http://[::ffff:10.0.0.1]/hook",
		"http://localhost:8080/hook",
	}
	create := func(s *Server, url string) error {
		_, err := s.CreateNotificationTarget(tenantCtx(), connect.NewRequest(&alertspb.CreateNotificationTargetRequest{
			Name: "hook", TargetType: alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_WEBHOOK, WebhookUrl: strPtr(url),
		}))
		return err
	}
	update := func(s *Server, url string) error {
		_, err := s.UpdateNotificationTarget(tenantCtx(), connect.NewRequest(&alertspb.UpdateNotificationTargetRequest{
			Id: "existing", WebhookUrl: strPtr(url),
		}))
		return err
	}
	wantInvalid := func(label string, err error) {
		t.Helper()
		if connect.CodeOf(err) != connect.CodeInvalidArgument || !errors.Is(err, httpclient.ErrInvalidEgressURL) {
			t.Errorf("%s = %v, want InvalidArgument wrapping ErrInvalidEgressURL", label, err)
		}
	}

	for _, managed := range []bool{true, false} {
		restore := httpclient.SetPublicEndpointsForTest(managed)
		s, store := newTestServer()
		store.targets["existing"] = &alerts.NotificationTargetRecord{ID: "existing", TenantID: tenant, TargetType: "webhook",
			WebhookURL: sql.NullString{String: "https://hooks.customer.example/old", Valid: true}}

		bad := invalid
		if managed {
			bad = append(append([]string{}, invalid...), managedOnly...)
		}
		for _, url := range bad {
			wantInvalid("create "+url, create(s, url))
			wantInvalid("update "+url, update(s, url))
		}
		if got := store.targets["existing"].WebhookURL.String; got != "https://hooks.customer.example/old" {
			t.Fatalf("rejected update changed the stored URL to %q", got)
		}
		if len(store.targets) != 1 {
			t.Fatalf("rejected creates stored %d targets", len(store.targets)-1)
		}
		good := []string{"https://hooks.customer.example/alert", "http://hooks.customer.example/alert?token=x"}
		if !managed {
			good = append(good, managedOnly...)
		}
		for _, url := range good {
			if err := create(s, url); err != nil {
				t.Errorf("managed=%v create %s = %v, want ok", managed, url, err)
			}
			if err := update(s, url); err != nil {
				t.Errorf("managed=%v update %s = %v, want ok", managed, url, err)
			}
		}
		restore()
	}
}

// What the tenant reads back from TestNotificationTarget carries no internal
// detail on a managed gateway, including for rows stored before validation.
func TestTestNotificationTargetMessageIsGenericWhenManaged(t *testing.T) {
	defer httpclient.SetPublicEndpointsForTest(true)()
	s, store := newTestServer()
	for id, url := range map[string]string{
		"metadata": "http://169.254.169.254/latest/meta-data/",
		"cluster":  "http://10.43.0.1:8080/hook",
		"loopback": "http://127.0.0.1:9/hook",
		"badrow":   "ftp://10.43.0.1/",
	} {
		store.targets[id] = &alerts.NotificationTargetRecord{ID: id, TenantID: tenant, Name: id, TargetType: "webhook",
			WebhookURL: sql.NullString{String: url, Valid: true}, WebhookHeaders: []byte("{}")}
		resp, err := s.TestNotificationTarget(tenantCtx(), connect.NewRequest(&alertspb.TestNotificationTargetRequest{Id: id}))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if resp.Msg.Success || resp.Msg.Message != httpclient.EgressFailedMessage {
			t.Fatalf("%s: success=%v message=%q, want failure with %q", id, resp.Msg.Success, resp.Msg.Message, httpclient.EgressFailedMessage)
		}
		for _, leak := range []string{"10.43", "169.254", "127.0.0.1", "dial", "connect"} {
			if strings.Contains(resp.Msg.Message, leak) {
				t.Fatalf("%s: message %q leaks %q", id, resp.Msg.Message, leak)
			}
		}
	}
}
