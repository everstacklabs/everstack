// Package workflowactions makes a fixed set of installed unary Connect
// procedures available to Studio. A workflow cannot choose a URL, set headers,
// supply a tenant or request an arbitrary procedure.
package workflowactions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/api/surfaceauth"
	rtconfig "github.com/everstacklabs/everstack/internal/domain/runtime_config"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

const MCPCall = "/everstack.mcp.v1.McpService/CallTool"

// Exposure is opt-in, including when an installed service adds new methods.
// Credential management, signed URLs, arbitrary code and workflow lifecycle
// methods are deliberately outside this catalog.
var supported = []struct{ category, service, methods string }{
	{"Models", "gateway.v1.GatewayService", "ListModels"},
	{"Models", "providers.v1.ModelDiscoveryService", "SearchModels ListCustomModels"},
	{"Models", "catalog.v1.CatalogService", "GetCatalogStatus GetChangelog GetNewModels"},
	{"Models", "providers.v1.ProvidersService", "ListProviderCatalog GetSyncStatus"},
	{"Agents", "agents.v1.AgentsService", "ListSessions ListReviews GetSpawnTree ListSpawnNodes ListAgentMemories ListDeploymentInvocations ListAgentTriggerExecutions"},
	{"OpenAI agents", "openai_agents.v1.OpenAIAgentsService", "ListSessions GetSessionUsage ListApprovals ListSessionArtifacts"},
	{"Sandboxes", "agents.v1.AgentsService", "GetSandboxOverview ListSandboxInstances ListSandboxTemplates ListSandboxCheckpoints ListSandboxExecutions ListSandboxEvents GetSandboxStats ListSandboxVolumes"},
	{"Functions", "functions.v1.FunctionsService", "ListFunctionExecutions GetFunctionExecution"},
	{"Memory", "memory.v1.MemoryService", "ListCollections GetCollection QueryCollection GetMemoryAnalytics"},
	{"MCP", "mcp.v1.McpService", "ListFederatedTools GetMcpServerHealth CallTool"},
	{"Channels", "channels.v1.ChannelsService", "ListChannelStatuses ListChannelSessions ListPlatformChannels"},
	{"Storage", "storage.v1.ObjectStorageService", "ListObjects GetStorageUsage GetUploadStatus"},
	{"Sites", "hosting.v1.SitesService", "ListSites GetSite ListSiteVersions GetHostingOverview"},
	{"Prompts", "prompts.v1.PromptService", "ListPrompts GetPrompt ListPromptVersions GetPromptVersion"},
	{"Datasets", "datasets.v1.DatasetService", "ListDatasets GetDataset ListDatasetItems GetDatasetItem ListDatasetVersions GetDatasetVersion ListScoreConfigs ListBuiltinMetrics CreateDatasetItem CreateDatasetItemBatch"},
	{"Evaluations", "datasets.v1.EvalService", "ListEvalRuns GetEvalRun GetEvalRunItems GetEvalRunSummary ListEvalSchedules ScoreOutput"},
	{"Annotations", "annotations.v1.AnnotationService", "ListQueues GetQueueStats ListQueueItems AddItemToQueue"},
	{"Traces", "traces.v1.TracesService", "ListRichTraces GetTraceByID GetTraceTree GetTraceLogs GetTraceScores ListTraceAnnotations CreateTraceAnnotation GetWorkflowMetrics GetTraceAnalytics GetPerformanceBreakdown ListObservationsByStep"},
	{"Metrics", "traces.v1.ObservabilityService", "GetMetricsTimeSeries GetMetricsBreakdown GetMetricsTable ListTraceSessions GetTraceSession ListTraceUsers GetOutcomeTimeSeries"},
	{"Events", "events.v1.EventsService", "GetEvent"},
	{"Alerts", "alerts.v1.AlertsService", "ListAlertRules ListAlertEvents GetAlertsSummary ListBuiltinRules"},
	{"Issues", "issues.v1.IssuesService", "ListIssues GetIssue ListIssueLabels"},
	{"Voice", "voice.v1.VoiceService", "ListVoiceCloneProfiles"},
}

type entry struct {
	action  *pb.WorkflowAction
	input   protoreflect.MessageDescriptor
	handler http.Handler
}

type Registry struct {
	mu      sync.RWMutex
	entries map[string]entry
}

func fields(desc protoreflect.MessageDescriptor, input bool) []*pb.WorkflowActionField {
	var out []*pb.WorkflowActionField
	for i := 0; i < desc.Fields().Len(); i++ {
		f := desc.Fields().Get(i)
		if input && identityField(f.JSONName()) {
			continue
		}
		field := &pb.WorkflowActionField{Name: f.JSONName(), Type: f.Kind().String()}
		if f.Kind() == protoreflect.MessageKind {
			field.Type = string(f.Message().Name())
		}
		if f.IsMap() {
			field.Type = "object"
		} else if f.IsList() {
			field.Type += "[]"
		}
		if f.Kind() == protoreflect.EnumKind {
			values := f.Enum().Values()
			for j := 0; j < values.Len(); j++ {
				field.Choices = append(field.Choices, string(values.Get(j).Name()))
			}
		}
		out = append(out, field)
	}
	return out
}

func identityField(name string) bool {
	switch name {
	case "tenantId", "organizationId", "instanceId", "orgId", "workspaceId":
		return true
	}
	return false
}

// Register receives the exact handler with its usual authentication,
// authorization, license, validation, retention and spend interceptors.
func (r *Registry) Register(prefix string, fd protoreflect.FileDescriptor, handler http.Handler) {
	serviceName := strings.Trim(prefix, "/")
	for _, group := range supported {
		if "everstack."+group.service != serviceName {
			continue
		}
		for i := 0; i < fd.Services().Len(); i++ {
			svc := fd.Services().Get(i)
			if string(svc.FullName()) != serviceName {
				continue
			}
			for _, method := range strings.Fields(group.methods) {
				md := svc.Methods().ByName(protoreflect.Name(method))
				if md == nil || md.IsStreamingServer() || md.IsStreamingClient() {
					continue
				}
				path := "/" + serviceName + "/" + method
				permission, ok := surfaceauth.AccessFor(path)
				if !ok || permission == "" {
					continue
				}
				action := &pb.WorkflowAction{Id: path, Category: group.category, Method: method, Permission: permission, Inputs: fields(md.Input(), true), Outputs: fields(md.Output(), false)}
				r.mu.Lock()
				if r.entries == nil {
					r.entries = make(map[string]entry)
				}
				r.entries[path] = entry{action, md.Input(), handler}
				r.mu.Unlock()
			}
		}
	}
}

func enabled(ctx context.Context, id string) bool {
	if svc, ok := ctx.Value(contextkeys.RuntimeConfigService).(*rtconfig.Service); ok && svc != nil {
		features := svc.GetFeatures(contextkeys.GetTenantID(ctx))
		if strings.HasPrefix(id, "/everstack.mcp.") && features.MCPGateway != nil && !features.MCPGateway.Enabled {
			return false
		}
		if strings.HasPrefix(id, "/everstack.agents.") && !features.EnableAgents {
			return false
		}
	}
	return true
}

func permittedByKey(ctx context.Context, id string) bool {
	return contextkeys.GetAPIKeyHash(ctx) == "" || surfaceauth.Procedure(contextkeys.GetAPIKeySurfaces(ctx), id)
}

func (r *Registry) List(ctx context.Context) []*pb.WorkflowAction {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var result []*pb.WorkflowAction
	for id, e := range r.entries {
		if id != MCPCall && permittedByKey(ctx, id) && enabled(ctx, id) {
			result = append(result, e.action)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Category == result[j].Category {
			return result[i].Id < result[j].Id
		}
		return result[i].Category < result[j].Category
	})
	return result
}

const maxActionBytes = 1 << 20

// Call has no network transport. In particular it never forwards a session
// cookie, a workflow's metadata or key material. Only a verified request
// principal may enter the target handler. Tenant identity alone is insufficient.
func (r *Registry) Call(ctx context.Context, tenant, id string, args map[string]any) (map[string]any, error) {
	if tenant == "" || contextkeys.GetTenantID(ctx) != tenant || !contextkeys.IsTenantAuthenticated(ctx) ||
		(!contextkeys.IsDashboardUser(ctx) && contextkeys.GetAPIKeyHash(ctx) == "") {
		return nil, errors.New("workspace actions require a signed-in user or an authenticated API key")
	}
	if r == nil {
		return nil, errors.New("workspace actions unavailable")
	}
	r.mu.RLock()
	e, ok := r.entries[id]
	r.mu.RUnlock()
	if !ok || !enabled(ctx, id) {
		return nil, errors.New("action unavailable on this gateway")
	}
	if !permittedByKey(ctx, id) {
		return nil, errors.New("the API key does not allow this action")
	}
	raw, err := json.Marshal(args)
	if err != nil || len(raw) > maxActionBytes {
		return nil, errors.New("action input must be a JSON object up to 1 MiB")
	}
	msg := dynamicpb.NewMessage(e.input)
	if err = protojson.Unmarshal(raw, msg); err != nil {
		return nil, fmt.Errorf("check the input names and types for %s", e.action.Method)
	}
	for i := 0; i < e.input.Fields().Len(); i++ {
		f := e.input.Fields().Get(i)
		if !identityField(f.JSONName()) {
			continue
		}
		if msg.Has(f) {
			return nil, errors.New("workspace identity is set by the gateway")
		}
		if f.JSONName() == "tenantId" && f.Kind() == protoreflect.StringKind && !f.IsList() {
			msg.Set(f, protoreflect.ValueOfString(tenant))
		}
	}
	raw, err = protojson.Marshal(msg)
	if err != nil {
		return nil, errors.New("cannot encode action input")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, id, bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("invalid action")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	w := &response{header: make(http.Header), status: http.StatusOK}
	e.handler.ServeHTTP(w, req)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if w.overflow {
		return nil, errors.New("workspace result exceeds 1 MiB, narrow the query or reduce page size")
	}
	if w.status != http.StatusOK {
		return nil, fmt.Errorf("%s failed (%d), check %s permission and inputs", e.action.Method, w.status, e.action.Permission)
	}
	var value map[string]any
	if json.Unmarshal(w.buf.Bytes(), &value) != nil || value == nil {
		return nil, errors.New("invalid action response")
	}
	return value, nil
}

type response struct {
	header   http.Header
	status   int
	buf      bytes.Buffer
	overflow bool
}

func (w *response) Header() http.Header  { return w.header }
func (w *response) WriteHeader(code int) { w.status = code }
func (w *response) Write(b []byte) (int, error) {
	if w.buf.Len()+len(b) > maxActionBytes {
		w.overflow = true
		return 0, errors.New("action response too large")
	}
	return w.buf.Write(b)
}
