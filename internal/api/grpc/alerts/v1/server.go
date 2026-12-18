package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/everstacklabs/everstack/internal/onboarding"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"net/http"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/alerts"
	"github.com/everstacklabs/everstack/internal/channels"
	"github.com/everstacklabs/everstack/internal/enterprise"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/providers/httpclient"
	alertspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1/alertsconnect"
	"github.com/google/uuid"
	gwruntime "github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// requireTenantID extracts the tenant id from context. Every alerts
// RPC was reading req.Msg.TenantId directly — Pattern A from the
// 2026-05-06 P0. This helper enforces the post-fix contract: tenant
// id from context only, PermissionDenied when missing.
func requireTenantID(ctx context.Context) (string, error) {
	if tid := contextkeys.GetTenantID(ctx); tid != "" {
		return tid, nil
	}
	return "", connect.NewError(connect.CodePermissionDenied, errors.New("tenant context missing"))
}

// Server implements the AlertsService gRPC server.
type Server struct {
	slackApp            *slackDestinationApp
	destinationCipher   *encryption.CredentialCipher
	ctx                 context.Context
	store               alerts.AlertStore
	evaluator           *alerts.Evaluator
	serviceInterceptors []connect.Interceptor
	// gate checks the alerts feature for one call; nil allows every call.
	gate func(ctx context.Context, procedure string) error
	// channelConfigs verifies a channel target's channel config belongs to
	// the caller's tenant. Nil refuses every channel config ID.
	channelConfigs ChannelConfigLookup
}

// ChannelConfigLookup loads a channel config scoped to one tenant, returning
// nil when no such config exists for that tenant. channels.PostgresStore
// implements it.
type ChannelConfigLookup interface {
	GetChannelConfig(ctx context.Context, id, tenantID string) (*channels.ChannelConfigRecord, error)
}

func (s *Server) SetDestinationCipher(cipher *encryption.CredentialCipher) {
	s.destinationCipher = cipher
}

func (s *Server) prepareDestination(record *alerts.NotificationTargetRecord, credential *string, creating bool) error {
	if !alerts.IsNativeDestination(record.TargetType) {
		if credential != nil {
			return connect.NewError(connect.CodeInvalidArgument, errors.New("unexpected destination credential"))
		}
		return nil
	}
	if record.ChannelConfigID.Valid || record.PlatformChannelRef.Valid || record.WebhookURL.Valid || len(record.EmailAddresses) != 0 || string(record.WebhookHeaders) != "{}" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("use only the credential for the selected destination"))
	}
	// An omitted edit must preserve a concurrent credential rotation.
	record.DestinationCiphertext = sql.NullString{}
	if credential == nil && !creating {
		return nil
	}
	if credential == nil {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("a destination credential is required"))
	}
	if err := alerts.ValidateDestinationCredential(record.TargetType, *credential); err != nil {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	sealed, err := s.destinationCipher.EncryptNewFor(record.TenantID, record.DestinationReference(), *credential)
	if err != nil {
		return connect.NewError(connect.CodeUnavailable, errors.New("destination credential storage unavailable"))
	}
	record.DestinationCiphertext = sql.NullString{String: sealed, Valid: true}
	return nil
}

// SetChannelConfigs sets the tenant-scoped channel config lookup used to
// validate channel notification targets on create and update.
func (s *Server) SetChannelConfigs(lookup ChannelConfigLookup) *Server {
	s.channelConfigs = lookup
	return s
}

// errChannelConfigNotFound is returned whether the channel config does not
// exist or belongs to another tenant, so callers cannot probe for other
// tenants' configs.
var errChannelConfigNotFound = connect.NewError(connect.CodeNotFound, errors.New("channel integration not found"))

// checkChannelConfig refuses a target whose channel config is not owned by
// tenantID. It runs for every target type that carries a channel config ID,
// not only channel targets: the column's foreign key is not tenant-scoped, so
// a webhook target could otherwise store another tenant's config ID (and the
// foreign key error would reveal whether it exists).
func (s *Server) checkChannelConfig(ctx context.Context, tenantID string, channelConfigID sql.NullString) error {
	if !channelConfigID.Valid || channelConfigID.String == "" {
		return nil
	}
	// Both columns are UUIDs; anything else cannot match and would make the
	// query fail instead of returning not found. Only the canonical spelling
	// is accepted, since uuid.Parse also takes URN and brace forms that
	// PostgreSQL rejects.
	parsed, err := uuid.Parse(channelConfigID.String)
	if err != nil || parsed.String() != strings.ToLower(channelConfigID.String) {
		return errChannelConfigNotFound
	}
	if _, err := uuid.Parse(tenantID); err != nil {
		return errChannelConfigNotFound
	}
	if s.channelConfigs == nil {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("channel integrations are not available on this gateway"))
	}
	cfg, err := s.channelConfigs.GetChannelConfig(ctx, channelConfigID.String, tenantID)
	if err != nil {
		return connect.NewError(connect.CodeInternal, fmt.Errorf("verify channel integration: %w", err))
	}
	if cfg == nil || !channels.SameTenant(cfg.TenantID, tenantID) {
		return errChannelConfigNotFound
	}
	return nil
}

// SetFeatureGate sets the alerts feature check, applied inside every
// handler after the tenant is known.
//
// It runs in the handler, not as a service interceptor, because service
// interceptors run before the global chain that authenticates the caller
// (internal/api/api.go registerConnectServer). A plan check there
// (enterprise.ManagedFeature) would see no verified tenant and refuse every
// Cloud tenant. In the handler it reads the tenant's own plan on managed
// gateways and the gateway license elsewhere (CheckWithPlan).
func (s *Server) SetFeatureGate(gate func(ctx context.Context, procedure string) error) *Server {
	s.gate = gate
	return s
}

func (s *Server) checkGate(ctx context.Context, procedure string) error {
	if s.gate == nil {
		return nil
	}
	return s.gate(ctx, procedure)
}

// CreateServer creates a new alerts Server.
func CreateServer(ctx context.Context, store alerts.AlertStore, evaluator *alerts.Evaluator) *Server {
	return &Server{slackApp: configuredSlackDestinationApp(), ctx: ctx, store: store, evaluator: evaluator}
}

// WithInterceptors adds service-specific interceptors that run before the
// global interceptor chain (e.g. feature gate).
func (s *Server) WithInterceptors(interceptors ...connect.Interceptor) *Server {
	s.serviceInterceptors = append(s.serviceInterceptors, interceptors...)
	return s
}

func (s *Server) RegisterConnectServer(opts ...connect.HandlerOption) (string, http.Handler) {
	// The service\'s own interceptors run first, then whatever the caller
	// supplied. connect accumulates interceptors across options, so this
	// preserves the previous ordering while letting the caller pass other
	// handler options through untouched.
	all := append([]connect.HandlerOption{connect.WithInterceptors(s.serviceInterceptors...)}, opts...)
	return alertsconnect.NewAlertsServiceHandler(s, all...)
}

func (s *Server) FileDescriptor() protoreflect.FileDescriptor {
	return alertspb.File_everstack_alerts_v1_alerts_service_proto
}

func (s *Server) AppName() string      { return alertsconnect.AlertsServiceName }
func (s *Server) MethodPrefix() string { return alertsconnect.AlertsServiceName }

func (s *Server) RegisterGateway(_ context.Context, _ *gwruntime.ServeMux, _ string, _ []grpc.DialOption) error {
	return nil
}

// ─── AlertRule CRUD ──────────────────────────────────────────────────

func (s *Server) CreateAlertRule(ctx context.Context, req *connect.Request[alertspb.CreateAlertRuleRequest]) (*connect.Response[alertspb.CreateAlertRuleResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceCreateAlertRuleProcedure); err != nil {
		return nil, err
	}
	msg := req.Msg
	// Issue alert rules are the three built-ins only: each extra one would
	// be another per-issue notification stream to evaluate and send.
	if strings.HasPrefix(strings.TrimSpace(msg.Metric), alerts.IssueMetricPrefix) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("issue alerts are built in; turn them on in the issue alerts section instead of creating a rule"))
	}
	if err := alerts.ValidateScoreMetric(strings.TrimSpace(msg.Metric)); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	filtersJSON := []byte("{}")
	if msg.Filters != nil {
		b, err := json.Marshal(msg.Filters.AsMap())
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid filters: %w", err))
		}
		filtersJSON = b
	}

	record := &alerts.AlertRuleRecord{
		ID:              uuid.New().String(),
		TenantID:        tenantID,
		Name:            msg.Name,
		Description:     msg.Description,
		Category:        categoryToString(msg.Category),
		Severity:        severityToString(msg.Severity),
		Metric:          msg.Metric,
		Operator:        operatorToString(msg.Operator),
		Threshold:       msg.Threshold,
		DurationSeconds: msg.DurationSeconds,
		Filters:         filtersJSON,
		Enabled:         msg.Enabled,
	}

	ctx = alerts.WithEntitlementPass(ctx)
	if record.Enabled {
		if err := alerts.CheckRuleCapacity(ctx, s.store, tenantID); err != nil {
			return nil, ruleWriteError(err)
		}
	}
	if err := s.store.CreateAlertRule(ctx, record, msg.TargetIds...); err != nil {
		return nil, ruleWriteError(err)
	}

	onboarding.Mark(ctx, tenantID, onboarding.T3, nil)
	logger.WithFields("rule", record.Name).Info("alerts: created alert rule")
	return connect.NewResponse(&alertspb.CreateAlertRuleResponse{Rule: ruleRecordToProto(record, msg.TargetIds)}), nil
}

func (s *Server) GetAlertRule(ctx context.Context, req *connect.Request[alertspb.GetAlertRuleRequest]) (*connect.Response[alertspb.GetAlertRuleResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceGetAlertRuleProcedure); err != nil {
		return nil, err
	}
	record, err := s.store.GetAlertRule(ctx, req.Msg.Id, tenantID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if record == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("alert rule not found"))
	}
	// A failed target read must not look like a rule with no destinations:
	// clients read this set before writing the full replacement back.
	targetIDs, err := s.store.GetRuleTargetIDs(ctx, record.ID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&alertspb.GetAlertRuleResponse{Rule: ruleRecordToProto(record, targetIDs)}), nil
}

func (s *Server) UpdateAlertRule(ctx context.Context, req *connect.Request[alertspb.UpdateAlertRuleRequest]) (*connect.Response[alertspb.UpdateAlertRuleResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceUpdateAlertRuleProcedure); err != nil {
		return nil, err
	}
	msg := req.Msg
	existing, err := s.store.GetAlertRule(ctx, msg.Id, tenantID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if existing == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("alert rule not found"))
	}
	if err := validateIssueRuleEdit(existing, msg); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	ctx = alerts.WithEntitlementPass(ctx)
	if msg.Enabled != nil && *msg.Enabled && !existing.Enabled {
		if err := alerts.CheckRuleCapacity(ctx, s.store, tenantID); err != nil {
			return nil, ruleWriteError(err)
		}
	}
	if msg.Name != nil {
		existing.Name = *msg.Name
	}
	if msg.Description != nil {
		existing.Description = *msg.Description
	}
	if msg.Category != nil {
		existing.Category = categoryToString(*msg.Category)
	}
	if msg.Severity != nil {
		existing.Severity = severityToString(*msg.Severity)
	}
	if msg.Metric != nil {
		if err := alerts.ValidateScoreMetric(strings.TrimSpace(*msg.Metric)); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		existing.Metric = *msg.Metric
	}
	if msg.Operator != nil {
		existing.Operator = operatorToString(*msg.Operator)
	}
	if msg.Threshold != nil {
		existing.Threshold = *msg.Threshold
	}
	if msg.DurationSeconds != nil {
		existing.DurationSeconds = *msg.DurationSeconds
	}
	if msg.Filters != nil {
		b, _ := json.Marshal(msg.Filters.AsMap())
		existing.Filters = b
	}
	if msg.Enabled != nil {
		existing.Enabled = *msg.Enabled
	}
	if msg.MutedUntil != nil {
		existing.MutedUntil = sql.NullTime{Time: msg.MutedUntil.AsTime(), Valid: true}
	}

	if err := s.store.UpdateAlertRule(ctx, existing, msg.TargetIds...); err != nil {
		return nil, ruleWriteError(err)
	}

	targetIDs, err := s.store.GetRuleTargetIDs(ctx, existing.ID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&alertspb.UpdateAlertRuleResponse{Rule: ruleRecordToProto(existing, targetIDs)}), nil
}

func (s *Server) DeleteAlertRule(ctx context.Context, req *connect.Request[alertspb.DeleteAlertRuleRequest]) (*connect.Response[alertspb.DeleteAlertRuleResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceDeleteAlertRuleProcedure); err != nil {
		return nil, err
	}
	if err := s.store.DeleteAlertRule(ctx, req.Msg.Id, tenantID); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&alertspb.DeleteAlertRuleResponse{}), nil
}

func (s *Server) ListAlertRules(ctx context.Context, req *connect.Request[alertspb.ListAlertRulesRequest]) (*connect.Response[alertspb.ListAlertRulesResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceListAlertRulesProcedure); err != nil {
		return nil, err
	}
	msg := req.Msg
	var category *string
	if msg.Category != nil && *msg.Category != alertspb.AlertCategory_ALERT_CATEGORY_UNSPECIFIED {
		c := categoryToString(*msg.Category)
		category = &c
	}
	var enabled *bool
	if msg.Enabled != nil {
		enabled = msg.Enabled
	}

	// The issue alert rules are always listed, switched off until the
	// tenant turns them on, so the alerts page can offer them without a
	// separate seeding step. A failure only means they are missing from
	// this read.
	if _, err := alerts.EnsureIssueRules(ctx, s.store, tenantID); err != nil {
		logger.WithError(err).Warn("alerts: could not add the issue alert rules")
	}

	records, total, err := s.store.ListAlertRules(ctx, tenantID, category, enabled, msg.Limit, msg.Offset)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	rules := make([]*alertspb.AlertRule, 0, len(records))
	for _, r := range records {
		targetIDs, err := s.store.GetRuleTargetIDs(ctx, r.ID)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		rules = append(rules, ruleRecordToProto(r, targetIDs))
	}
	return connect.NewResponse(&alertspb.ListAlertRulesResponse{Rules: rules, Total: total}), nil
}

// ─── NotificationTarget CRUD ─────────────────────────────────────────

func (s *Server) CreateNotificationTarget(ctx context.Context, req *connect.Request[alertspb.CreateNotificationTargetRequest]) (*connect.Response[alertspb.CreateNotificationTargetResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceCreateNotificationTargetProcedure); err != nil {
		return nil, err
	}
	msg := req.Msg
	if err := alerts.CheckTargetType(ctx, tenantID, targetTypeToString(msg.TargetType)); err != nil {
		return nil, targetPolicyError(err)
	}
	if err := validateWebhookURL(msg.WebhookUrl); err != nil {
		return nil, err
	}
	if targetTypeToString(msg.TargetType) == "email" {
		if err := alerts.CheckEmailRecipients(ctx, tenantID, msg.EmailAddresses); err != nil {
			return nil, targetPolicyError(err)
		}
		if err := alerts.CheckEmailTargetCapacity(ctx, s.store, tenantID); err != nil {
			return nil, targetPolicyError(err)
		}
	}

	webhookHeaders := []byte("{}")
	if msg.WebhookHeaders != nil {
		b, _ := json.Marshal(msg.WebhookHeaders.AsMap())
		webhookHeaders = b
	}

	record := &alerts.NotificationTargetRecord{
		ID:                 uuid.New().String(),
		TenantID:           tenantID,
		Name:               msg.Name,
		TargetType:         targetTypeToString(msg.TargetType),
		ChannelConfigID:    optionalStringToNullString(msg.ChannelConfigId),
		PlatformChannelRef: optionalStringToNullString(msg.PlatformChannelRef),
		WebhookURL:         optionalStringToNullString(msg.WebhookUrl),
		WebhookHeaders:     webhookHeaders,
		EmailAddresses:     nonNilStrings(msg.EmailAddresses),
		MinSeverity:        severityToString(msg.MinSeverity),
		Enabled:            msg.Enabled,
	}
	if err := s.checkChannelConfig(ctx, tenantID, record.ChannelConfigID); err != nil {
		return nil, err
	}

	credential := msg.DestinationCredential
	if msg.SlackGrant != nil {
		if record.TargetType != "slack" || credential != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("choose one Slack connection method"))
		}
		webhook, err := s.slackWebhook(ctx, tenantID, msg.SlackGrant)
		if err != nil {
			return nil, err
		}
		credential = &webhook
	}
	if err := s.prepareDestination(record, credential, true); err != nil {
		return nil, err
	}
	if err := s.store.CreateNotificationTarget(ctx, record); err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("create notification target: %w", err))
	}

	logger.WithFields("target", record.Name).Info("alerts: created notification target")
	return connect.NewResponse(&alertspb.CreateNotificationTargetResponse{Target: targetRecordToProto(record)}), nil
}

func (s *Server) GetNotificationTarget(ctx context.Context, req *connect.Request[alertspb.GetNotificationTargetRequest]) (*connect.Response[alertspb.GetNotificationTargetResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceGetNotificationTargetProcedure); err != nil {
		return nil, err
	}
	record, err := s.store.GetNotificationTarget(ctx, req.Msg.Id, tenantID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if record == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("notification target not found"))
	}
	return connect.NewResponse(&alertspb.GetNotificationTargetResponse{Target: targetRecordToProto(record)}), nil
}

func (s *Server) UpdateNotificationTarget(ctx context.Context, req *connect.Request[alertspb.UpdateNotificationTargetRequest]) (*connect.Response[alertspb.UpdateNotificationTargetResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceUpdateNotificationTargetProcedure); err != nil {
		return nil, err
	}
	msg := req.Msg
	existing, err := s.store.GetNotificationTarget(ctx, msg.Id, tenantID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if existing == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("notification target not found"))
	}

	targetType := existing.TargetType
	if msg.TargetType != nil {
		targetType = targetTypeToString(*msg.TargetType)
	}
	if err := alerts.CheckTargetType(ctx, tenantID, targetType); err != nil {
		return nil, targetPolicyError(err)
	}
	if existing.TargetType != targetType && (alerts.IsNativeDestination(existing.TargetType) || alerts.IsNativeDestination(targetType)) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("create a new destination to change its provider"))
	}
	existing.TargetType = targetType
	if msg.Name != nil {
		existing.Name = *msg.Name
	}
	if msg.ChannelConfigId != nil {
		existing.ChannelConfigID = optionalStringToNullString(msg.ChannelConfigId)
	}
	if msg.PlatformChannelRef != nil {
		existing.PlatformChannelRef = optionalStringToNullString(msg.PlatformChannelRef)
	}
	if msg.WebhookUrl != nil {
		if err := validateWebhookURL(msg.WebhookUrl); err != nil {
			return nil, err
		}
		existing.WebhookURL = optionalStringToNullString(msg.WebhookUrl)
	}
	if msg.WebhookHeaders != nil {
		b, _ := json.Marshal(msg.WebhookHeaders.AsMap())
		existing.WebhookHeaders = b
	}
	if len(msg.EmailAddresses) > 0 {
		if err := alerts.CheckEmailRecipients(ctx, tenantID, msg.EmailAddresses); err != nil {
			return nil, targetPolicyError(err)
		}
		existing.EmailAddresses = msg.EmailAddresses
	}
	if msg.MinSeverity != nil {
		existing.MinSeverity = severityToString(*msg.MinSeverity)
	}
	if msg.Enabled != nil {
		existing.Enabled = *msg.Enabled
	}
	// Checked on the merged record, so flipping a target to channel cannot
	// activate a foreign channel config ID stored on it earlier.
	if err := s.checkChannelConfig(ctx, tenantID, existing.ChannelConfigID); err != nil {
		return nil, err
	}

	if err := s.prepareDestination(existing, msg.DestinationCredential, false); err != nil {
		return nil, err
	}
	if err := s.store.UpdateNotificationTarget(ctx, existing); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("notification target not found"))
		}
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&alertspb.UpdateNotificationTargetResponse{Target: targetRecordToProto(existing)}), nil
}

func (s *Server) DeleteNotificationTarget(ctx context.Context, req *connect.Request[alertspb.DeleteNotificationTargetRequest]) (*connect.Response[alertspb.DeleteNotificationTargetResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceDeleteNotificationTargetProcedure); err != nil {
		return nil, err
	}
	if err := s.store.DeleteNotificationTarget(ctx, req.Msg.Id, tenantID); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&alertspb.DeleteNotificationTargetResponse{}), nil
}

func (s *Server) ListNotificationTargets(ctx context.Context, req *connect.Request[alertspb.ListNotificationTargetsRequest]) (*connect.Response[alertspb.ListNotificationTargetsResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceListNotificationTargetsProcedure); err != nil {
		return nil, err
	}
	msg := req.Msg
	var targetType *string
	if msg.TargetType != nil && *msg.TargetType != alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_UNSPECIFIED {
		t := targetTypeToString(*msg.TargetType)
		targetType = &t
	}

	records, total, err := s.store.ListNotificationTargets(ctx, tenantID, targetType, msg.Limit, msg.Offset)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	targets := make([]*alertspb.NotificationTarget, 0, len(records))
	for _, r := range records {
		targets = append(targets, targetRecordToProto(r))
	}
	return connect.NewResponse(&alertspb.ListNotificationTargetsResponse{Targets: targets, Total: total}), nil
}

func (s *Server) TestNotificationTarget(ctx context.Context, req *connect.Request[alertspb.TestNotificationTargetRequest]) (*connect.Response[alertspb.TestNotificationTargetResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceTestNotificationTargetProcedure); err != nil {
		return nil, err
	}
	var target *alerts.NotificationTargetRecord
	if req.Msg.DraftType != nil || req.Msg.DestinationCredential != nil {
		kind := targetTypeToString(req.Msg.GetDraftType())
		if req.Msg.Id != "" || !alerts.IsNativeDestination(kind) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("choose a native destination to test"))
		}
		if err := alerts.CheckTargetType(ctx, tenantID, kind); err != nil {
			return nil, targetPolicyError(err)
		}
		target = &alerts.NotificationTargetRecord{ID: uuid.NewString(), TenantID: tenantID, TargetType: kind, WebhookHeaders: []byte("{}")}
		if err := s.prepareDestination(target, req.Msg.DestinationCredential, true); err != nil {
			return nil, err
		}
	} else {
		target, err = s.store.GetNotificationTarget(ctx, req.Msg.Id, tenantID)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		if target == nil {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("notification target not found"))
		}
	}
	if s.evaluator == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("alert delivery unavailable"))
	}
	if err := s.evaluator.TestNotificationTarget(ctx, target); err != nil {
		return connect.NewResponse(&alertspb.TestNotificationTargetResponse{
			Success: false,
			Message: err.Error(),
		}), nil
	}

	return connect.NewResponse(&alertspb.TestNotificationTargetResponse{
		Success: true,
		Message: "Test notification sent successfully",
	}), nil
}

// ─── AlertEvent Operations ───────────────────────────────────────────

func (s *Server) ListAlertEvents(ctx context.Context, req *connect.Request[alertspb.ListAlertEventsRequest]) (*connect.Response[alertspb.ListAlertEventsResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceListAlertEventsProcedure); err != nil {
		return nil, err
	}
	msg := req.Msg
	var ruleID *string
	if msg.AlertRuleId != nil && *msg.AlertRuleId != "" {
		ruleID = msg.AlertRuleId
	}
	var status *string
	if msg.Status != nil && *msg.Status != alertspb.AlertEventStatus_ALERT_EVENT_STATUS_UNSPECIFIED {
		st := eventStatusToString(*msg.Status)
		status = &st
	}

	records, total, err := s.store.ListAlertEvents(ctx, tenantID, ruleID, status, msg.Limit, msg.Offset)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	events := make([]*alertspb.AlertEvent, 0, len(records))
	for _, r := range records {
		events = append(events, eventRecordToProto(r))
	}
	return connect.NewResponse(&alertspb.ListAlertEventsResponse{Events: events, Total: total}), nil
}

func (s *Server) AcknowledgeAlert(ctx context.Context, req *connect.Request[alertspb.AcknowledgeAlertRequest]) (*connect.Response[alertspb.AcknowledgeAlertResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceAcknowledgeAlertProcedure); err != nil {
		return nil, err
	}
	// One conditional write, by id within the tenant: only a firing event
	// can be acknowledged.
	changed, err := s.store.AcknowledgeEvent(ctx, req.Msg.Id, tenantID, req.Msg.AcknowledgedBy)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	found, err := s.eventAfterChange(ctx, req.Msg.Id, tenantID, changed, "only a firing alert can be acknowledged")
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&alertspb.AcknowledgeAlertResponse{Event: eventRecordToProto(found)}), nil
}

func (s *Server) ResolveAlert(ctx context.Context, req *connect.Request[alertspb.ResolveAlertRequest]) (*connect.Response[alertspb.ResolveAlertResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceResolveAlertProcedure); err != nil {
		return nil, err
	}
	changed, err := s.store.ResolveEvent(ctx, req.Msg.Id, tenantID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	found, err := s.eventAfterChange(ctx, req.Msg.Id, tenantID, changed, "the alert is already resolved")
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&alertspb.ResolveAlertResponse{Event: eventRecordToProto(found)}), nil
}

// eventAfterChange reads an event back after a conditional change: NotFound
// when the tenant has no such event, FailedPrecondition when it exists but
// was not in a state the change applies to.
func (s *Server) eventAfterChange(ctx context.Context, id, tenantID string, changed bool, refused string) (*alerts.AlertEventWithRule, error) {
	found, err := s.store.GetAlertEvent(ctx, id, tenantID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if found == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("alert event not found"))
	}
	if !changed {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(refused))
	}
	return found, nil
}

func targetPolicyError(err error) error {
	if errors.Is(err, alerts.ErrTargetTypeUnavailable) || errors.Is(err, alerts.ErrEmailRecipientLimit) ||
		errors.Is(err, alerts.ErrEmailTargetLimit) || errors.Is(err, alerts.ErrTooManyRecipients) {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return ruleWriteError(err)
}

func ruleWriteError(err error) error {
	var capErr *alerts.RuleCapError
	if errors.As(err, &capErr) {
		return connect.NewError(connect.CodeResourceExhausted, err)
	}
	if errors.Is(err, enterprise.ErrPlanLookupUnavailable) {
		return connect.NewError(connect.CodeUnavailable, errors.New("Unable to check your alert plan. Please try again."))
	}
	if errors.Is(err, alerts.ErrForeignTarget) {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	return connect.NewError(connect.CodeInternal, err)
}

// spikeWindows are the windows an issue.spike rule accepts, in seconds: at
// most a day, so the window and the one before it are a cheap scan.
var spikeWindows = map[int32]bool{900: true, 1800: true, 3600: true, 21600: true, 86400: true}

// validateIssueRuleEdit limits changes to the built-in issue rules to
// switching them, their targets, and the spike threshold and window; and
// keeps every other rule from becoming an issue rule.
func validateIssueRuleEdit(existing *alerts.AlertRuleRecord, msg *alertspb.UpdateAlertRuleRequest) error {
	if !strings.HasPrefix(existing.Metric, alerts.IssueMetricPrefix) {
		if msg.Metric != nil && strings.HasPrefix(strings.TrimSpace(*msg.Metric), alerts.IssueMetricPrefix) {
			return errors.New("a rule cannot be turned into an issue alert; use the built-in issue alerts")
		}
		return nil
	}
	if msg.Name != nil || msg.Description != nil || msg.Category != nil || msg.Severity != nil ||
		msg.Metric != nil || msg.Operator != nil || msg.Filters != nil || msg.MutedUntil != nil {
		return errors.New("an issue alert accepts changes to enabled, targets, threshold and window only")
	}
	if existing.Metric != alerts.IssueMetricSpike {
		if msg.Threshold != nil || msg.DurationSeconds != nil {
			return errors.New("only the spike alert has a threshold and window")
		}
		return nil
	}
	if msg.Threshold != nil {
		t := *msg.Threshold
		if t < 1 || t > 1_000_000 || t != float64(int64(t)) {
			return errors.New("the spike threshold is a whole number of events from 1 to 1,000,000")
		}
	}
	if msg.DurationSeconds != nil && !spikeWindows[*msg.DurationSeconds] {
		return errors.New("the spike window is 15 minutes, 30 minutes, 1 hour, 6 hours or 24 hours")
	}
	return nil
}

// ─── Builtin + Summary ──────────────────────────────────────────────

func (s *Server) SeedBuiltinRules(ctx context.Context, req *connect.Request[alertspb.SeedBuiltinRulesRequest]) (*connect.Response[alertspb.SeedBuiltinRulesResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceSeedBuiltinRulesProcedure); err != nil {
		return nil, err
	}
	count, err := alerts.SeedSelectedBuiltinRules(ctx, s.store, tenantID, req.Msg.GetBuiltinKeys())
	if err != nil {
		var unknown *alerts.UnknownBuiltinKeyError
		if errors.As(err, &unknown) {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("seed builtin rules: %w", err))
	}
	logger.WithFields("count", count, "tenant", tenantID).Info("alerts: seeded builtin rules")
	return connect.NewResponse(&alertspb.SeedBuiltinRulesResponse{SeededCount: count}), nil
}

func (s *Server) ListBuiltinRules(ctx context.Context, req *connect.Request[alertspb.ListBuiltinRulesRequest]) (*connect.Response[alertspb.ListBuiltinRulesResponse], error) {
	if _, err := requireTenantID(ctx); err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceListBuiltinRulesProcedure); err != nil {
		return nil, err
	}
	builtins := alerts.PickableBuiltinRules()
	out := make([]*alertspb.BuiltinRuleTemplate, 0, len(builtins))
	for _, b := range builtins {
		out = append(out, &alertspb.BuiltinRuleTemplate{
			Key:             b.Key,
			Name:            b.Name,
			Description:     b.Description,
			Category:        stringToCategory(b.Category),
			Severity:        stringToSeverity(b.Severity),
			Metric:          b.Metric,
			Operator:        stringToOperator(b.Operator),
			Threshold:       b.Threshold,
			DurationSeconds: b.DurationSeconds,
		})
	}
	return connect.NewResponse(&alertspb.ListBuiltinRulesResponse{Rules: out}), nil
}

func (s *Server) ListAlertScoreNames(ctx context.Context, req *connect.Request[alertspb.ListAlertScoreNamesRequest]) (*connect.Response[alertspb.ListAlertScoreNamesResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceListAlertScoreNamesProcedure); err != nil {
		return nil, err
	}
	names, err := s.evaluator.ScoreNames(ctx, tenantID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("list score names: %w", err))
	}
	out := make([]*alertspb.AlertScoreName, 0, len(names))
	for _, n := range names {
		out = append(out, &alertspb.AlertScoreName{
			Name:       n.Name,
			DataType:   n.DataType,
			Count:      int64(n.Count),
			LastSeenAt: timestamppb.New(n.LastSeen),
		})
	}
	return connect.NewResponse(&alertspb.ListAlertScoreNamesResponse{Names: out}), nil
}

func (s *Server) GetAlertsSummary(ctx context.Context, req *connect.Request[alertspb.GetAlertsSummaryRequest]) (*connect.Response[alertspb.GetAlertsSummaryResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkGate(ctx, alertsconnect.AlertsServiceGetAlertsSummaryProcedure); err != nil {
		return nil, err
	}
	summary, err := s.store.GetAlertsSummary(ctx, tenantID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&alertspb.GetAlertsSummaryResponse{
		Summary: &alertspb.AlertsSummary{
			FiringCount:       summary.FiringCount,
			AcknowledgedCount: summary.AcknowledgedCount,
			TotalRules:        summary.TotalRules,
			EnabledRules:      summary.EnabledRules,
		},
	}), nil
}

// ─── Helpers ─────────────────────────────────────────────────────────

func ruleRecordToProto(r *alerts.AlertRuleRecord, targetIDs []string) *alertspb.AlertRule {
	rule := &alertspb.AlertRule{
		Id:              r.ID,
		TenantId:        r.TenantID,
		Name:            r.Name,
		Description:     r.Description,
		Category:        stringToCategory(r.Category),
		Severity:        stringToSeverity(r.Severity),
		Metric:          r.Metric,
		Operator:        stringToOperator(r.Operator),
		Threshold:       r.Threshold,
		DurationSeconds: r.DurationSeconds,
		Enabled:         r.Enabled,
		TargetIds:       targetIDs,
		CreatedAt:       timestamppb.New(r.CreatedAt),
		UpdatedAt:       timestamppb.New(r.UpdatedAt),
	}
	if r.BuiltinKey.Valid {
		rule.BuiltinKey = &r.BuiltinKey.String
	}
	if r.MutedUntil.Valid {
		rule.MutedUntil = timestamppb.New(r.MutedUntil.Time)
	}
	if len(r.Filters) > 0 {
		var fMap map[string]interface{}
		if json.Unmarshal(r.Filters, &fMap) == nil {
			if s, err := structpb.NewStruct(fMap); err == nil {
				rule.Filters = s
			}
		}
	}
	return rule
}

func targetRecordToProto(r *alerts.NotificationTargetRecord) *alertspb.NotificationTarget {
	target := &alertspb.NotificationTarget{
		Id:             r.ID,
		TenantId:       r.TenantID,
		Name:           r.Name,
		TargetType:     stringToTargetType(r.TargetType),
		EmailAddresses: r.EmailAddresses,
		MinSeverity:    stringToSeverity(r.MinSeverity),
		Enabled:        r.Enabled,
		CreatedAt:      timestamppb.New(r.CreatedAt),
		UpdatedAt:      timestamppb.New(r.UpdatedAt),
	}
	if r.ChannelConfigID.Valid {
		target.ChannelConfigId = &r.ChannelConfigID.String
	}
	if r.PlatformChannelRef.Valid {
		target.PlatformChannelRef = &r.PlatformChannelRef.String
	}
	if r.WebhookURL.Valid {
		target.WebhookUrl = &r.WebhookURL.String
	}
	if len(r.WebhookHeaders) > 0 {
		var hMap map[string]interface{}
		if json.Unmarshal(r.WebhookHeaders, &hMap) == nil {
			if s, err := structpb.NewStruct(hMap); err == nil {
				target.WebhookHeaders = s
			}
		}
	}
	return target
}

func eventRecordToProto(r *alerts.AlertEventWithRule) *alertspb.AlertEvent {
	event := &alertspb.AlertEvent{
		Id:                r.ID,
		TenantId:          r.TenantID,
		AlertRuleId:       r.AlertRuleID,
		AlertRuleName:     r.AlertRuleName,
		Severity:          stringToSeverity(r.Severity),
		Status:            stringToEventStatus(r.Status),
		MetricValue:       r.MetricValue,
		Threshold:         r.Threshold,
		FiredAt:           timestamppb.New(r.FiredAt),
		NotificationCount: r.NotificationCount,
		Subject:           r.Subject,
		IssueFingerprint:  alerts.IssueFingerprintFromSubject(r.Subject),
	}
	if r.AcknowledgedAt.Valid {
		event.AcknowledgedAt = timestamppb.New(r.AcknowledgedAt.Time)
	}
	if r.AcknowledgedBy.Valid {
		event.AcknowledgedBy = &r.AcknowledgedBy.String
	}
	if r.ResolvedAt.Valid {
		event.ResolvedAt = timestamppb.New(r.ResolvedAt.Time)
	}
	if r.LastNotifiedAt.Valid {
		event.LastNotifiedAt = timestamppb.New(r.LastNotifiedAt.Time)
	}
	return event
}

func categoryToString(c alertspb.AlertCategory) string {
	switch c {
	case alertspb.AlertCategory_ALERT_CATEGORY_PERFORMANCE:
		return "performance"
	case alertspb.AlertCategory_ALERT_CATEGORY_COST:
		return "cost"
	case alertspb.AlertCategory_ALERT_CATEGORY_PROVIDER:
		return "provider"
	case alertspb.AlertCategory_ALERT_CATEGORY_CUSTOM:
		return "custom"
	case alertspb.AlertCategory_ALERT_CATEGORY_ISSUES:
		return "issues"
	default:
		return "custom"
	}
}

func stringToCategory(s string) alertspb.AlertCategory {
	switch s {
	case "performance":
		return alertspb.AlertCategory_ALERT_CATEGORY_PERFORMANCE
	case "cost":
		return alertspb.AlertCategory_ALERT_CATEGORY_COST
	case "provider":
		return alertspb.AlertCategory_ALERT_CATEGORY_PROVIDER
	case "custom":
		return alertspb.AlertCategory_ALERT_CATEGORY_CUSTOM
	case "issues":
		return alertspb.AlertCategory_ALERT_CATEGORY_ISSUES
	default:
		return alertspb.AlertCategory_ALERT_CATEGORY_UNSPECIFIED
	}
}

func severityToString(s alertspb.AlertSeverity) string {
	switch s {
	case alertspb.AlertSeverity_ALERT_SEVERITY_CRITICAL:
		return "critical"
	case alertspb.AlertSeverity_ALERT_SEVERITY_WARNING:
		return "warning"
	case alertspb.AlertSeverity_ALERT_SEVERITY_INFO:
		return "info"
	default:
		return "warning"
	}
}

func stringToSeverity(s string) alertspb.AlertSeverity {
	switch s {
	case "critical":
		return alertspb.AlertSeverity_ALERT_SEVERITY_CRITICAL
	case "warning":
		return alertspb.AlertSeverity_ALERT_SEVERITY_WARNING
	case "info":
		return alertspb.AlertSeverity_ALERT_SEVERITY_INFO
	default:
		return alertspb.AlertSeverity_ALERT_SEVERITY_UNSPECIFIED
	}
}

func operatorToString(o alertspb.ComparisonOperator) string {
	switch o {
	case alertspb.ComparisonOperator_COMPARISON_OPERATOR_GT:
		return ">"
	case alertspb.ComparisonOperator_COMPARISON_OPERATOR_LT:
		return "<"
	case alertspb.ComparisonOperator_COMPARISON_OPERATOR_GTE:
		return ">="
	case alertspb.ComparisonOperator_COMPARISON_OPERATOR_LTE:
		return "<="
	default:
		return ">"
	}
}

func stringToOperator(s string) alertspb.ComparisonOperator {
	switch s {
	case ">":
		return alertspb.ComparisonOperator_COMPARISON_OPERATOR_GT
	case "<":
		return alertspb.ComparisonOperator_COMPARISON_OPERATOR_LT
	case ">=":
		return alertspb.ComparisonOperator_COMPARISON_OPERATOR_GTE
	case "<=":
		return alertspb.ComparisonOperator_COMPARISON_OPERATOR_LTE
	default:
		return alertspb.ComparisonOperator_COMPARISON_OPERATOR_UNSPECIFIED
	}
}

func targetTypeToString(t alertspb.NotificationTargetType) string {
	switch t {
	case alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_CHANNEL:
		return "channel"
	case alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_WEBHOOK:
		return "webhook"
	case alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_SLACK:
		return "slack"
	case alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_DISCORD:
		return "discord"
	case alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_TEAMS:
		return "teams"
	case alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_PAGERDUTY:
		return "pagerduty"
	case alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_GOOGLE_CHAT:
		return "google_chat"
	case alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_EMAIL:
		return "email"
	default:
		return "channel"
	}
}

func stringToTargetType(s string) alertspb.NotificationTargetType {
	switch s {
	case "channel":
		return alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_CHANNEL
	case "webhook":
		return alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_WEBHOOK
	case "slack":
		return alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_SLACK
	case "discord":
		return alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_DISCORD
	case "teams":
		return alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_TEAMS
	case "pagerduty":
		return alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_PAGERDUTY
	case "google_chat":
		return alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_GOOGLE_CHAT
	case "email":
		return alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_EMAIL
	default:
		return alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_UNSPECIFIED
	}
}

func eventStatusToString(s alertspb.AlertEventStatus) string {
	switch s {
	case alertspb.AlertEventStatus_ALERT_EVENT_STATUS_FIRING:
		return "firing"
	case alertspb.AlertEventStatus_ALERT_EVENT_STATUS_ACKNOWLEDGED:
		return "acknowledged"
	case alertspb.AlertEventStatus_ALERT_EVENT_STATUS_RESOLVED:
		return "resolved"
	default:
		return "firing"
	}
}

func stringToEventStatus(s string) alertspb.AlertEventStatus {
	switch s {
	case "firing":
		return alertspb.AlertEventStatus_ALERT_EVENT_STATUS_FIRING
	case "acknowledged":
		return alertspb.AlertEventStatus_ALERT_EVENT_STATUS_ACKNOWLEDGED
	case "resolved":
		return alertspb.AlertEventStatus_ALERT_EVENT_STATUS_RESOLVED
	default:
		return alertspb.AlertEventStatus_ALERT_EVENT_STATUS_UNSPECIFIED
	}
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// validateWebhookURL refuses a webhook URL the notifier would not call, so the
// tenant gets a clear error when saving rather than a failed delivery later.
// An absent or empty URL is left to the existing handling.
func validateWebhookURL(u *string) error {
	if u == nil || *u == "" {
		return nil
	}
	if err := httpclient.ValidateEgressURL(*u); err != nil {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("webhook_url: %w", err))
	}
	return nil
}

func optionalStringToNullString(s *string) sql.NullString {
	if s == nil || *s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: *s, Valid: true}
}
