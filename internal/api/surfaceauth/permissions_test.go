package surfaceauth

import (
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
