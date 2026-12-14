package v1

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	"github.com/everstacklabs/everstack/internal/database/migrations"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/docker"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1/agentsconnect"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/google/uuid"
)

func tinyProject() *pb.SaveSandboxProjectRequest {
	return &pb.SaveSandboxProjectRequest{Name: "Numbers", RequestId: uuid.NewString(), Runner: "python", TestPath: "test.py", Files: []*pb.SandboxProjectFile{
		{Path: "app.py", Content: "def answer(): return 0\n"},
		{Path: "test.py", Content: `import os, socket
from app import answer
assert not any(k in os.environ for k in ['OPENAI_API_KEY','ANTHROPIC_API_KEY','GITHUB_TOKEN','EVS_API_KEY','PROVIDER_MARKER'])
assert all(name == 'lo' for _, name in socket.if_nameindex())
assert not os.path.exists('/var/run/secrets/kubernetes.io/serviceaccount/token')
assert answer() == 42
print('checked 42')
`},
	}}
}

func TestPGCodingPermissions(t *testing.T) {
	db := pgscratch.New(t, "coding_permissions")
	ddl, err := os.ReadFile("../../../../database/migrations/sql/postgres/sandbox_coding_projects_20261213171000/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, db, string(ddl))
	s := &Server{db: db}
	ctx := contextkeys.WithTenantID(t.Context(), "shared-org")
	scoped := func(instance string, scopes ...string) context.Context {
		caps, err := apikey.PermissionCapabilities("restricted", scopes)
		if err != nil {
			t.Fatal(err)
		}
		return tenant.WithConfig(contextkeys.WithAPIKeySurfaces(ctx, caps), &tenant.Config{InstanceID: instance, OrganizationID: "shared-org"})
	}
	owner := scoped("a", "sandboxes.read", "sandboxes.write")
	read := scoped("a", "sandboxes.read")
	if _, err := s.SaveSandboxProject(read, connect.NewRequest(tinyProject())); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatal("read-only write", err)
	}
	saved, err := s.SaveSandboxProject(owner, connect.NewRequest(tinyProject()))
	if err != nil {
		t.Fatal(err)
	}
	get := connect.NewRequest(&pb.GetSandboxProjectRequest{ProjectId: saved.Msg.ProjectId})
	if _, err = s.GetSandboxProject(scoped("b", "sandboxes.read"), get); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatal("cross-instance read", err)
	}
	if _, err = s.GetSandboxProject(read, get); err != nil {
		t.Fatal(err)
	}
	if _, err = s.StartSandboxCodingTask(owner, connect.NewRequest(&pb.StartSandboxCodingTaskRequest{})); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatal("missing inference scope", err)
	}
	// A test-only run still needs sandbox read and write, and gets as far as
	// the missing runner without an inference grant or a model provider.
	offline := connect.NewRequest(&pb.StartSandboxCodingTaskRequest{TestOnly: true})
	if _, err = s.StartSandboxCodingTask(read, offline); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatal("read-only test run", err)
	}
	if _, err = s.StartSandboxCodingTask(owner, offline); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal("offline run required inference", err)
	}
	if _, err = s.ControlSandboxCodingTask(owner, connect.NewRequest(&pb.ControlSandboxCodingTaskRequest{Action: "steer"})); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatal("missing inference scope on steer", err)
	}
	if _, err = s.StartSandboxCodingTask(scoped("a", "inference.write", "sandboxes.write"), connect.NewRequest(&pb.StartSandboxCodingTaskRequest{})); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatal("write-only key could read source", err)
	}
	if _, err = s.SaveSandboxProject(owner, connect.NewRequest(&pb.SaveSandboxProjectRequest{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatal("invalid input", err)
	}
	if _, err = s.DeleteSandboxProject(read, connect.NewRequest(&pb.DeleteSandboxProjectRequest{ProjectId: saved.Msg.ProjectId, Head: 1})); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatal("read-only delete", err)
	}
}

type codingFixtureProvider struct {
	resolvingTestProvider
	owner string
	calls atomic.Int32
}

func (p *codingFixtureProvider) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	if contextkeys.GetTenantID(ctx) != p.owner || len(req.Tools) != 0 || len(req.Messages) != 2 || req.Sampling.MaxTokens != 4096 {
		return gw.ChatCompletionResponse{}, errors.New("wrong route or settings")
	}
	msg := *req.Messages[1].Content[0].Text
	if strings.Contains(msg, os.Getenv("PROVIDER_MARKER")) {
		return gw.ChatCompletionResponse{}, errors.New("gateway credential in model input")
	}
	content := "def answer(): return 42\n"
	file := "app.py"
	if strings.Contains(msg, "test.cjs") {
		content = "module.exports = 42\n"
		file = "app.cjs"
	}
	if p.calls.Add(1) == 1 {
		content = "def answer(): return 41\n"
	}
	encoded, _ := json.Marshal(map[string]any{"changes": []map[string]string{{"path": file, "content": content}}})
	text := string(encoded)
	return gw.ChatCompletionResponse{Choices: []gw.Choice{{FinishReason: "stop", Message: gw.Message{Role: gw.RoleAssistant, Content: []gw.ContentPart{{Type: "text", Text: &text}}}}}, Usage: gw.Usage{PromptTokens: 110, CompletionTokens: 20, TotalTokens: 130}}, nil
}

func TestPGDockerCodingTaskConnect(t *testing.T) {
	image := os.Getenv("EVS_QUALIFY_CODING_IMAGE")
	if image == "" {
		t.Skip("set EVS_QUALIFY_CODING_IMAGE to a local fullstack image ID")
	}
	u, err := url.Parse(os.Getenv(pgscratch.EnvDSN))
	if !strings.HasPrefix(image, "sha256:") || len(image) != 71 || err != nil || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") {
		t.Fatal("use a pinned local image and disposable loopback PostgreSQL")
	}
	q := u.Query()
	q.Set("search_path", "everstack,public")
	u.RawQuery = q.Encode()
	t.Setenv(pgscratch.EnvDSN, u.String())
	t.Setenv("PROVIDER_MARKER", uuid.NewString())
	db := pgscratch.New(t, "coding_runner")
	root, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	if err = migrations.Ensure(t.Context(), db, "postgres"); err != nil {
		t.Fatal(err)
	}
	owner := uuid.NewString()
	b, err := docker.New(docker.DockerConfig{LabelPrefix: "everstack.coding." + owner})
	if err != nil {
		t.Fatal(err)
	}
	global := sandbox.DefaultGlobalSandboxConfig()
	global.Enabled = true
	global.DefaultImage = image
	global.WarmImages = nil
	mgr := sandbox.NewManager(b, global)
	mgr.SetDBForTest(db)
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		if err := mgr.DestroyAll(cleanup); err != nil {
			t.Error(err)
		}
		if remaining, err := b.List(cleanup); err != nil || len(remaining) > 0 {
			t.Errorf("sandbox cleanup: %d, %v", len(remaining), err)
		}
	})
	provider := &codingFixtureProvider{resolvingTestProvider: resolvingTestProvider{name: "fixture", model: "edit"}, owner: owner}
	registry := gw.NewRegistry()
	registry.Register(provider)
	engine := agentrt.NewEngine(nil, nil, nil)
	engine.SetProviderSource(&perTenantProviderSource{bundles: map[string]tenantProviderBundle{owner: {registry, gw.NewRouter(registry, map[string]string{"edit": "fixture"})}}})
	s := &Server{db: db, engine: engine, sandboxMgr: mgr}
	_, handler := s.RegisterConnectServer()
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(contextkeys.WithTenantID(r.Context(), owner)))
	}))
	defer httpServer.Close()
	c := agentsconnect.NewAgentsServiceClient(httpServer.Client(), httpServer.URL, connect.WithProtoJSON())
	ctx := t.Context()
	seen := map[string]bool{}
	checkCompute := func(a *pb.SandboxCodingAttempt) {
		t.Helper()
		// The offline runner allocates one vCPU, 1 GiB of memory and included disk.
		want := float64(a.ComputeSeconds) * (global.Pricing.CPUPerHourUSD + global.Pricing.MemoryGBPerHourUSD) / 3600
		if a.SandboxId == "" || seen[a.SandboxId] || a.ComputeSeconds <= 0 || a.ComputeStatus != "settled" ||
			a.SettledComputeUsd == nil || !(math.Abs(*a.SettledComputeUsd-want) < 1e-12) {
			t.Fatalf("want distinct sandbox with gross compute $%.10f, got %v", want, a)
		}
		seen[a.SandboxId] = true
	}
	for _, runner := range []string{"python", "node"} {
		src := tinyProject()
		if runner == "node" {
			src.Runner = runner
			src.TestPath = "test.cjs"
			src.Files = []*pb.SandboxProjectFile{{Path: "app.cjs", Content: "module.exports = 0\n"}, {Path: "test.cjs", Content: `const assert = require('assert')
assert.deepStrictEqual(Object.keys(require('os').networkInterfaces()), ['lo'])
assert.strictEqual(process.env.PROVIDER_MARKER, undefined)
assert.strictEqual(require('./app.cjs'), 42)
console.log('checked 42')
`}}
		}
		p, err := c.SaveSandboxProject(ctx, connect.NewRequest(src))
		if err != nil {
			t.Fatal(err)
		}
		in := &pb.StartSandboxCodingTaskRequest{ProjectId: p.Msg.ProjectId, BaseVersion: 1, Model: "@fixture/edit", RequestId: uuid.NewString(), MaxAttempts: 2, Prompt: "Return the number 42"}
		caller, disconnect := context.WithCancel(ctx)
		launched, err := c.StartSandboxCodingTask(caller, connect.NewRequest(in))
		disconnect()
		if err != nil {
			t.Fatal(err)
		}
		replay, err := c.StartSandboxCodingTask(ctx, connect.NewRequest(in))
		if err != nil || replay.Msg.TaskId != launched.Msg.TaskId {
			t.Fatal("start replay", err)
		}
		query := &pb.GetSandboxCodingTaskRequest{ProjectId: in.ProjectId, TaskId: launched.Msg.TaskId, AfterSequence: launched.Msg.Cursor}
		var last *pb.SandboxCodingTask
		for until := time.Now().Add(80 * time.Second); time.Now().Before(until); {
			res, err := c.GetSandboxCodingTask(ctx, connect.NewRequest(query))
			if err != nil {
				t.Fatal(err)
			}
			last = res.Msg
			for _, e := range last.Events {
				if e.Sequence != query.AfterSequence+1 {
					t.Fatal("event gap")
				}
				query.AfterSequence = e.Sequence
				t.Logf("%s %d %s", runner, e.Sequence, e.Kind)
			}
			if last.Status != "running" {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if last == nil || last.Status != "passed" || last.Diff == "" {
			t.Fatalf("unexpected %s result %v", runner, last)
		}
		for _, a := range last.Attempts {
			checkCompute(a)
			if a.Provider != "fixture" || a.InputTokens != 110 || a.ModelEstimateUsd != nil || a.FirstCommandMs == 0 || a.WorkloadReadyMs < a.FirstCommandMs {
				t.Fatalf("invalid receipt %v", a)
			}
			t.Logf("%s %d %s first=%d ready=%d runtime=%ds gross USD=%.10f", runner, a.Number, a.Outcome, a.FirstCommandMs, a.WorkloadReadyMs, a.ComputeSeconds, *a.SettledComputeUsd)
		}
		if last.Attempts[len(last.Attempts)-1].Output != "checked 42" {
			t.Fatal("workload did not run")
		}
		accept := &pb.ControlSandboxCodingTaskRequest{Action: "accept", RequestId: uuid.NewString(), TaskId: last.TaskId, ProjectId: last.ProjectId, ProposedDigest: last.ProposedDigest}
		accepted, err := c.ControlSandboxCodingTask(ctx, connect.NewRequest(accept))
		if err != nil || accepted.Msg.AcceptedVersion != 2 {
			t.Fatal("accept", err)
		}
		// Hand the accepted version to a standalone test run. Reconnect
		// after submission and ensure the model and project stay untouched.
		calls := provider.calls.Load()
		run := &pb.StartSandboxCodingTaskRequest{ProjectId: in.ProjectId, BaseVersion: 2, RequestId: uuid.NewString(), TestOnly: true}
		disconnected, cancel := context.WithCancel(ctx)
		tests, err := c.StartSandboxCodingTask(disconnected, connect.NewRequest(run))
		cancel()
		if err != nil || !tests.Msg.TestOnly || tests.Msg.CanSteer {
			t.Fatal("starting tests", err)
		}
		again, err := c.StartSandboxCodingTask(ctx, connect.NewRequest(run))
		if err != nil || again.Msg.TaskId != tests.Msg.TaskId {
			t.Fatal("replayed test run", err)
		}
		for until := time.Now().Add(80 * time.Second); time.Now().Before(until); {
			tests, err = c.GetSandboxCodingTask(ctx, connect.NewRequest(&pb.GetSandboxCodingTaskRequest{ProjectId: run.ProjectId, TaskId: again.Msg.TaskId}))
			if err != nil {
				t.Fatal(err)
			}
			if tests.Msg.Status != "running" {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		result := tests.Msg
		if !result.TestOnly || result.Status != "passed" || len(result.Attempts) != 1 || result.Model != "" || result.Diff != "" ||
			result.AcceptedVersion != 0 || result.ProposedDigest != "" || calls != provider.calls.Load() {
			t.Fatal("unexpected offline test outcome", result.Status)
		}
		a := result.Attempts[0]
		checkCompute(a)
		if a.Output != "checked 42" || a.Provider != "" || a.InputTokens != 0 ||
			a.FirstCommandMs == 0 || a.WorkloadReadyMs < a.FirstCommandMs {
			t.Fatalf("invalid offline receipt %v", a)
		}
		t.Logf("%s tests-only first=%d ready=%d runtime=%ds gross USD=%.10f", runner, a.FirstCommandMs, a.WorkloadReadyMs, a.ComputeSeconds, *a.SettledComputeUsd)
		if remaining, err := b.List(ctx); err != nil || len(remaining) > 0 {
			t.Fatalf("sandbox leak: %d, %v", len(remaining), err)
		}
	}
	if provider.calls.Load() != 3 {
		t.Fatal("duplicate/missing calls", provider.calls.Load())
	}
	var records int
	if err := db.GetContext(ctx, &records, "SELECT count(*) FROM sandbox_usage_records WHERE tenant_id = $1", owner); err != nil || records != 5 || records != len(seen) {
		t.Fatalf("want one compute record per failed, passed or offline attempt, got %d for %d sandboxes: %v", records, len(seen), err)
	}
}
