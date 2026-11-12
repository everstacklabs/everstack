package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	alertsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1/alertsconnect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
)

type alertsHandler struct {
	alertsconnect.UnimplementedAlertsServiceHandler
	mu            sync.Mutex
	createdRule   *alertsv1.CreateAlertRuleRequest
	createdTarget *alertsv1.CreateNotificationTargetRequest
	ruleDeletes   int
	targetDeletes int
	emptyRules    bool
	emptyTargets  bool
}

func (h *alertsHandler) ListAlertRules(_ context.Context, req *connect.Request[alertsv1.ListAlertRulesRequest]) (*connect.Response[alertsv1.ListAlertRulesResponse], error) {
	if h.emptyRules || req.Msg.GetOffset() > 0 {
		return connect.NewResponse(&alertsv1.ListAlertRulesResponse{}), nil
	}
	return connect.NewResponse(&alertsv1.ListAlertRulesResponse{Rules: []*alertsv1.AlertRule{testRule()}}), nil
}

func (h *alertsHandler) GetAlertRule(context.Context, *connect.Request[alertsv1.GetAlertRuleRequest]) (*connect.Response[alertsv1.GetAlertRuleResponse], error) {
	return connect.NewResponse(&alertsv1.GetAlertRuleResponse{Rule: testRule()}), nil
}

func (h *alertsHandler) CreateAlertRule(_ context.Context, req *connect.Request[alertsv1.CreateAlertRuleRequest]) (*connect.Response[alertsv1.CreateAlertRuleResponse], error) {
	h.mu.Lock()
	h.createdRule = req.Msg
	h.mu.Unlock()
	rule := testRule()
	rule.Name = req.Msg.GetName()
	return connect.NewResponse(&alertsv1.CreateAlertRuleResponse{Rule: rule}), nil
}

func (h *alertsHandler) UpdateAlertRule(_ context.Context, req *connect.Request[alertsv1.UpdateAlertRuleRequest]) (*connect.Response[alertsv1.UpdateAlertRuleResponse], error) {
	rule := testRule()
	if req.Msg.Enabled != nil {
		rule.Enabled = *req.Msg.Enabled
	}
	return connect.NewResponse(&alertsv1.UpdateAlertRuleResponse{Rule: rule}), nil
}

func (h *alertsHandler) DeleteAlertRule(context.Context, *connect.Request[alertsv1.DeleteAlertRuleRequest]) (*connect.Response[alertsv1.DeleteAlertRuleResponse], error) {
	h.ruleDeletes++
	return connect.NewResponse(&alertsv1.DeleteAlertRuleResponse{}), nil
}

func (h *alertsHandler) ListNotificationTargets(_ context.Context, req *connect.Request[alertsv1.ListNotificationTargetsRequest]) (*connect.Response[alertsv1.ListNotificationTargetsResponse], error) {
	if h.emptyTargets || req.Msg.GetOffset() > 0 {
		return connect.NewResponse(&alertsv1.ListNotificationTargetsResponse{}), nil
	}
	headers, _ := structpb.NewStruct(map[string]any{"Authorization": "Bearer secret-header"})
	return connect.NewResponse(&alertsv1.ListNotificationTargetsResponse{Targets: []*alertsv1.NotificationTarget{{
		Id: "target-1", Name: "deploys", TargetType: alertsv1.NotificationTargetType_NOTIFICATION_TARGET_TYPE_WEBHOOK,
		WebhookUrl: ptr("https://hooks.example.test/path?token=secret-token"), WebhookHeaders: headers,
		MinSeverity: alertsv1.AlertSeverity_ALERT_SEVERITY_WARNING, Enabled: true,
	}}}), nil
}

func (h *alertsHandler) CreateNotificationTarget(_ context.Context, req *connect.Request[alertsv1.CreateNotificationTargetRequest]) (*connect.Response[alertsv1.CreateNotificationTargetResponse], error) {
	h.mu.Lock()
	h.createdTarget = req.Msg
	h.mu.Unlock()
	return connect.NewResponse(&alertsv1.CreateNotificationTargetResponse{Target: &alertsv1.NotificationTarget{
		Id: "target-created", Name: req.Msg.GetName(), TargetType: req.Msg.GetTargetType(), WebhookUrl: req.Msg.WebhookUrl,
		WebhookHeaders: req.Msg.GetWebhookHeaders(), MinSeverity: req.Msg.GetMinSeverity(), Enabled: req.Msg.GetEnabled(),
	}}), nil
}

func (h *alertsHandler) DeleteNotificationTarget(context.Context, *connect.Request[alertsv1.DeleteNotificationTargetRequest]) (*connect.Response[alertsv1.DeleteNotificationTargetResponse], error) {
	h.targetDeletes++
	return connect.NewResponse(&alertsv1.DeleteNotificationTargetResponse{}), nil
}

func (h *alertsHandler) TestNotificationTarget(context.Context, *connect.Request[alertsv1.TestNotificationTargetRequest]) (*connect.Response[alertsv1.TestNotificationTargetResponse], error) {
	return connect.NewResponse(&alertsv1.TestNotificationTargetResponse{Success: true, Message: "sent"}), nil
}

func testRule() *alertsv1.AlertRule {
	return &alertsv1.AlertRule{
		Id: "rule-1", Name: "latency", Category: alertsv1.AlertCategory_ALERT_CATEGORY_PERFORMANCE,
		Severity: alertsv1.AlertSeverity_ALERT_SEVERITY_WARNING, Metric: "latency_ms",
		Operator: alertsv1.ComparisonOperator_COMPARISON_OPERATOR_GT, Threshold: 500,
		DurationSeconds: 300, Enabled: true,
	}
}

func TestRulesListGetAndEmpty(t *testing.T) {
	server := newAlertsServer(t, &alertsHandler{})
	out, _, err := executeAlerts(t, server.URL, nil, "-o", "json", "rules", "list")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(out), &decoded); err != nil || len(decoded["rules"].([]any)) != 1 {
		t.Fatalf("list output = %s, err = %v", out, err)
	}
	out, _, err = executeAlerts(t, server.URL, nil, "rules", "get", "rule-1")
	if err != nil || !strings.Contains(out, "latency") {
		t.Fatalf("get output = %s, err = %v", out, err)
	}
	out, _, err = executeAlerts(t, newAlertsServer(t, &alertsHandler{emptyRules: true}).URL, nil, "rules", "list")
	if err != nil || !strings.Contains(out, "Create one") {
		t.Fatalf("empty output = %s, err = %v", out, err)
	}
}

func TestRuleCreateReadsYAMLAndFlagsOverride(t *testing.T) {
	handler := &alertsHandler{}
	path := filepath.Join(t.TempDir(), "rule.yaml")
	if err := os.WriteFile(path, []byte("name: latency\ncategory: performance\nseverity: warning\nmetric: latency_ms\noperator: gt\nthreshold: 500\nduration_seconds: 300\nenabled: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := executeAlerts(t, newAlertsServer(t, handler).URL, nil, "rules", "create", "-f", path, "--threshold", "750")
	if err != nil {
		t.Fatal(err)
	}
	handler.mu.Lock()
	req := handler.createdRule
	handler.mu.Unlock()
	if req.GetName() != "latency" || req.GetThreshold() != 750 || req.GetDurationSeconds() != 300 {
		t.Fatalf("create request = %+v", req)
	}
}

func TestRuleDeleteRequiresConfirmationAndHonorsYes(t *testing.T) {
	handler := &alertsHandler{}
	server := newAlertsServer(t, handler)
	_, _, err := executeAlerts(t, server.URL, nil, "rules", "delete", "rule-1")
	if err == nil || !strings.Contains(err.Error(), "cancelled") || handler.ruleDeletes != 0 {
		t.Fatalf("without yes: err=%v deletes=%d", err, handler.ruleDeletes)
	}
	if _, _, err := executeAlerts(t, server.URL, nil, "--yes", "rules", "delete", "rule-1"); err != nil {
		t.Fatal(err)
	}
	if handler.ruleDeletes != 1 {
		t.Fatalf("deletes = %d", handler.ruleDeletes)
	}
}

func TestTargetsMaskSecretsAndEmptyState(t *testing.T) {
	const secret = "secret-token"
	server := newAlertsServer(t, &alertsHandler{})
	out, _, err := executeAlerts(t, server.URL, nil, "-o", "json", "targets", "list")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, secret) || strings.Contains(out, "secret-header") || !strings.Contains(out, "https://hooks.example.test/***") {
		t.Fatalf("masked output = %s", out)
	}
	out, _, err = executeAlerts(t, newAlertsServer(t, &alertsHandler{emptyTargets: true}).URL, nil, "targets", "list")
	if err != nil || !strings.Contains(out, "Create one") {
		t.Fatalf("empty output = %s, err = %v", out, err)
	}
}

func TestTargetCreateReadsSecretFromStdinAndNeverPrintsIt(t *testing.T) {
	handler := &alertsHandler{}
	const secret = "https://hooks.example.test/path?token=top-secret"
	out, stderr, err := executeAlerts(t, newAlertsServer(t, handler).URL, strings.NewReader(secret+"\n"), "-o", "json", "targets", "create", "--name", "deploys", "--type", "webhook")
	if err != nil {
		t.Fatal(err)
	}
	handler.mu.Lock()
	req := handler.createdTarget
	handler.mu.Unlock()
	if req.GetWebhookUrl() != secret {
		t.Fatalf("webhook URL = %q", req.GetWebhookUrl())
	}
	if strings.Contains(out, "top-secret") || strings.Contains(stderr, "top-secret") {
		t.Fatalf("secret leaked; stdout=%q stderr=%q", out, stderr)
	}
}

func TestTargetDeleteRequiresConfirmationAndHonorsYes(t *testing.T) {
	handler := &alertsHandler{}
	server := newAlertsServer(t, handler)
	_, _, err := executeAlerts(t, server.URL, nil, "targets", "delete", "target-1")
	if err == nil || handler.targetDeletes != 0 {
		t.Fatalf("without yes: err=%v deletes=%d", err, handler.targetDeletes)
	}
	if _, _, err := executeAlerts(t, server.URL, nil, "--yes", "targets", "delete", "target-1"); err != nil {
		t.Fatal(err)
	}
	if handler.targetDeletes != 1 {
		t.Fatalf("deletes = %d", handler.targetDeletes)
	}
}

func newAlertsServer(t *testing.T, handler alertsconnect.AlertsServiceHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := alertsconnect.NewAlertsServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func executeAlerts(t *testing.T, apiURL string, input io.Reader, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_OUTPUT", "")
	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test-key", "--tenant-id", "tenant-1", "alerts"}, args...))
	if input != nil {
		root.SetIn(input)
	}
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err := root.ExecuteContext(context.Background())
	return stdout.String(), stderr.String(), err
}

func ptr[T any](value T) *T { return &value }
