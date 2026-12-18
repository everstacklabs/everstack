package surfaceauth

import (
	"slices"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/apikey"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/memory/v1"
)

func TestRestrictedAndReadOnlyAcrossTransports(t *testing.T) {
	read, _ := apikey.PermissionCapabilities("read_only", nil)
	inference, _ := apikey.PermissionCapabilities("restricted", []string{"inference.write"})
	none, _ := apikey.PermissionCapabilities("restricted", nil)
	for _, path := range []string{"/v1/chat/completions", "/openai/v1/chat/completions", "/v1/responses", "/openai/v1/embeddings", "/v1/messages"} {
		if HTTP(read, "POST", path) || HTTP(none, "POST", path) || !HTTP(inference, "POST", path) {
			t.Fatalf("inference permissions: %s", path)
		}
	}
	if !Procedure(read, "/everstack.gateway.v1.GatewayService/ListModels") || Procedure(read, "/everstack.memory.v1.MemoryService/QueryCollection") {
		t.Fatal("billable reads treated as free reads")
	}
	for _, caps := range [][]string{read, inference, none} {
		for _, proc := range []string{"CreateApiKey", "UpdateApiKey", "RegenerateApiKey", "DeleteApiKey"} {
			if Procedure(caps, "/everstack.api_key.v1.ApiKeyService/"+proc) {
				t.Fatal("key privilege escalation")
			}
		}
		for _, path := range []string{"/v1/api-key/create", "/v1/api-key/update", "/v1/not-yet-classified", "/v1/models/../api-key/create"} {
			if HTTP(caps, "POST", path) {
				t.Fatalf("allowed %s", path)
			}
		}
		if Procedure(caps, "/everstack.agents.v1.AgentsService/GetAndDeleteEverything") {
			t.Fatal("new method inherited permission")
		}
	}
	if HTTP(read, "POST", "/everstack.gateway.v1.GatewayService/ChatCompletion") {
		t.Fatal("HTTP Connect path bypass")
	}
	if !HTTP(read, "GET", "/v1/models") || HTTP(inference, "GET", "/v1/models") {
		t.Fatal("independent scopes lost")
	}
}

func TestRegistryContainsOnlyValidScopes(t *testing.T) {
	for proc, scope := range procedurePermissions {
		if !apikey.ValidPermission(scope) {
			t.Fatalf("%s: invalid %s", proc, scope)
		}
	}
}

func TestEvaluationCheckPermission(t *testing.T) {
	key, err := apikey.PermissionCapabilities("restricted", []string{"eval_checks.write"})
	if err != nil {
		t.Fatal(err)
	}
	read, _ := apikey.PermissionCapabilities("read_only", nil)
	inference, _ := apikey.PermissionCapabilities("restricted", []string{"inference.write"})
	allowed := map[string]bool{
		"/everstack.datasets.v1.EvalService/StartEvaluationCheck": true,
		"/everstack.datasets.v1.EvalService/GetEvaluationCheck":   true,
	}
	for proc := range procedureRules {
		if Procedure(key, proc) != allowed[proc] {
			t.Errorf("unexpected access: %s", proc)
		}
		if allowed[proc] && (Procedure(read, proc) || Procedure(inference, proc)) {
			t.Errorf("other keys cover %s", proc)
		}
	}
	if !HTTP(key, "POST", "/v1/evaluations/e/checks") || !HTTP(key, "GET", "/v1/evaluations/e/checks/r") ||
		HTTP(key, "GET", "/v1/evaluations/e") || HTTP(key, "POST", "/v1/eval-runs") || HTTP(key, "POST", "/v1/chat/completions") {
		t.Fatal("CI scope does not match HTTP routes")
	}
}

func TestEvaluationReadAccess(t *testing.T) {
	const eval = "/everstack.datasets.v1.EvalService/"
	const review = "/everstack.annotations.v1.AnnotationService/"
	type route struct{ procedure, verb, path string }
	evals := []route{
		{eval + "GetEvaluation", "GET", "/v1/evaluations/e"},
		{eval + "ListEvaluations", "GET", "/v1/evaluations"},
		{eval + "GetEvalRun", "GET", "/v1/eval-runs/r"},
		{eval + "ListEvalRuns", "GET", "/v1/eval-runs"},
		{eval + "GetEvalRunSummary", "GET", "/v1/eval-runs/r/summary"},
		{eval + "GetDatasetQuality", "POST", "/v1/evaluations/quality/datasets"},
		{eval + "GetTrafficQuality", "POST", "/v1/evaluations/quality/traffic"},
	}
	annotations := []route{
		{review + "GetQueue", "GET", "/v1/annotation-queues/q"},
		{review + "ListQueues", "GET", "/v1/annotation-queues"},
		{review + "GetQueueStats", "GET", "/v1/annotation-queues/q/stats"},
	}
	agreement := route{eval + "GetReviewQuality", "POST", "/v1/evaluations/quality/reviews"}
	all := append(slices.Concat(evals, annotations), agreement)
	for _, tc := range []struct {
		name    string
		scopes  []string
		allowed []route
	}{
		{"empty", nil, nil},
		{"evals", []string{"evals.read"}, evals},
		{"annotations", []string{"annotations.read"}, annotations},
		{"both", []string{"evals.read", "annotations.read"}, all},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caps, err := apikey.PermissionCapabilities("restricted", tc.scopes)
			if err != nil {
				t.Fatal(err)
			}
			allowed := map[string]bool{}
			for _, r := range tc.allowed {
				allowed[r.procedure] = true
			}
			for procedure := range procedureRules {
				want := allowed[procedure]
				if Procedure(caps, procedure) != want || HTTP(caps, "POST", procedure) != want {
					t.Errorf("RPC or Connect permission for %s should be %v", procedure, want)
				}
			}
			for _, r := range all {
				if HTTP(caps, r.verb, r.path) != allowed[r.procedure] {
					t.Errorf("REST permission mismatch for %s %s", r.verb, r.path)
				}
			}
			for _, r := range []route{
				{"", "POST", "/v1/eval-runs"}, {"", "POST", "/v1/evaluations/e/checks"},
				{"", "GET", "/v1/eval-runs/r/items"}, {"", "GET", "/v1/annotation-queues/q/items"},
				{"", "DELETE", "/v1/evaluations/e"}, {"", "POST", "/v1/chat/completions"},
			} {
				if HTTP(caps, r.verb, r.path) {
					t.Errorf("unexpected access to %s %s", r.verb, r.path)
				}
			}
		})
	}
	for _, caps := range [][]string{
		{apikey.ReadOnlyPolicy},
		{apikey.RestrictedPolicy, "api:observability.read", "api:eval_checks.write"},
		{string(apikey.SurfaceInference)},
	} {
		for _, r := range all {
			if Procedure(caps, r.procedure) || HTTP(caps, "POST", r.procedure) || HTTP(caps, r.verb, r.path) {
				t.Errorf("existing scoped key %v gained %s", caps, r.procedure)
			}
		}
	}
}

func TestSandboxProcedureForLogin(t *testing.T) {
	for _, tc := range []struct{ method, path, want string }{
		{"POST", "/v1/sandbox", "CreateSandbox"},
		{"GET", "/v1/sandbox/instances", "ListSandboxInstances"},
		{"GET", "/v1/sandbox/sbx_1/events", "ListSandboxEvents"},
		{"GET", "/v1/sandbox/egress/events", ""},
		{"GET", "/v1/sandbox/traffic", ""},
		// These raw routes authenticate device logins separately. None may
		// acquire an implicit generated sandbox procedure.
		{"GET", "/v1/hosting/capabilities", ""},
		{"GET", "/v1/hosting/prices", ""},
		{"GET", "/v1/hosting/projects", ""},
		{"POST", "/v1/hosting/projects", ""},
		{"PATCH", "/v1/hosting/projects/p", ""},
		{"DELETE", "/v1/hosting/projects/p", ""},
		{"GET", "/v1/hosting/projects/shop/environments/production", ""},
		{"POST", "/v1/hosting/projects/p/environments/e/placements", ""},
		{"DELETE", "/v1/hosting/projects/p/environments/e/placements/c", ""},
		{"GET", "/v1/hosting/unplaced", ""},
		{"GET", "/v1/hosting/usage", ""},
		{"GET", "/v1/hosting/projects/p/usage", ""},
		{"GET", "/v1/sandbox/instances/sbx_1/app/releases/release/preview", ""},
		{"GET", "/v1/sandbox/instances/sbx_1/app/releases/release/icon", ""},
		{"POST", "/v1/sandbox/app-services/db/probe", ""},
		{"POST", "/v1/sandbox/app-services/db/inspect", ""},
		{"GET", "/v1/sandbox/app-services/db/connect", ""},
		{"POST", "/v1/sandbox/instances/sbx_1/computer/unknown", ""},
		{"GET", "/v1/sandbox/instances/events", ""},
		{"GET", "/v1/settings/ssh-keys", "ListSSHKeys"},
		{"GET", "/v1/settings/otlp", ""},
		{"GET", "/v1/sandbox-recovery/checkpoints", "ListSandboxCheckpoints"},
		{"GET", "/v1/volumes", "ListSandboxVolumes"},
		{"GET", "/v1/workflows", ""},
		{"POST", "/v1/chat/completions", ""},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			proc, ok := SandboxProcedure(tc.method, tc.path)
			if tc.want == "" {
				if ok {
					t.Errorf("unexpected login route %s", proc)
				}
				return
			}
			if !ok || proc != "/everstack.agents.v1.AgentsService/"+tc.want {
				t.Errorf("got %q, %v, want %s", proc, ok, tc.want)
			}
		})
	}
}

// The shared door needs write, because only the handler can tell a status
// query from a change. TestProductionAccessOperations covers the handler.
func TestSandboxAccessRouteNeedsWrite(t *testing.T) {
	const proc = "/everstack.agents.v1.AgentsService/UpdateSandboxAccess"
	const path = "/v1/sandbox/instances/box/access"
	if grant, ok := AccessFor(proc); !ok || grant != "sandboxes.write" {
		t.Fatal("access changes must need the sandbox write grant")
	}
	for _, scope := range []string{"sandboxes.read", "sandboxes.write", "agents.read"} {
		caps, err := apikey.PermissionCapabilities("restricted", []string{scope})
		if err != nil {
			t.Fatal(err)
		}
		want := scope == "sandboxes.write"
		if Procedure(caps, proc) != want || HTTP(caps, "POST", proc) != want || HTTP(caps, "POST", path) != want {
			t.Errorf("unexpected access route decision for %s", scope)
		}
	}
}
