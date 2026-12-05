package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/billing/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/license/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/types/descriptorpb"
)

func TestResolveMethodShortAndLongNames(t *testing.T) {
	methods := registryMethods()
	for _, query := range []string{
		"cli.Whoami",
		"CLIService/Whoami",
		"cli.CLIService/Whoami",
		"everstack.cli.v1.CLIService/Whoami",
	} {
		method, err := resolveMethod(methods, query)
		if err != nil {
			t.Fatalf("resolveMethod(%q) error = %v", query, err)
		}
		if got := method.fullName(); got != "everstack.cli.v1.CLIService/Whoami" {
			t.Fatalf("resolveMethod(%q) = %q", query, got)
		}
	}
}

func TestResolveMethodReportsAmbiguousCandidates(t *testing.T) {
	methods := ambiguousMethods(t)
	_, err := resolveMethod(methods, "sample.Lookup")
	if err == nil {
		t.Fatal("resolveMethod() error = nil, want ambiguity")
	}
	for _, want := range []string{"ambiguous", "FirstService/Lookup", "SecondService/Lookup"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("ambiguity error missing %q: %v", want, err)
		}
	}
}

func TestListJSONExcludesDeniedServices(t *testing.T) {
	stdout, _, err := executeAPI(t, "", "-o", "json", "list")
	if err != nil {
		t.Fatalf("api list: %v", err)
	}
	var result struct {
		Methods []listMethodOutput `json:"methods"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode list JSON: %v\n%s", err, stdout)
	}
	if len(result.Methods) == 0 {
		t.Fatal("api list returned no methods")
	}
	for _, item := range result.Methods {
		lower := strings.ToLower(item.Method)
		for _, excluded := range []string{"billing.", "controlplane.", "operations.", "license.", "firecracker.", "identity."} {
			if strings.HasPrefix(lower, excluded) {
				t.Fatalf("api list contains excluded service %q: %s", excluded, item.Method)
			}
		}
		if strings.Contains(lower, "internalservice/") {
			t.Fatalf("api list contains internal service: %s", item.Method)
		}
	}
	if !strings.Contains(stdout, "scores.ScoreService/") {
		t.Fatalf("api list missing linked ScoreService:\n%s", stdout)
	}
}

func TestCallRefusesDeniedService(t *testing.T) {
	_, _, err := executeAPI(t, "", "call", "everstack.billing.v1.BillingService/GetSubscription")
	if err == nil || !strings.Contains(err.Error(), "not available in the CLI") {
		t.Fatalf("denied call error = %v", err)
	}
}

func TestValidateRequestJSONReportsUnknownFields(t *testing.T) {
	method, err := resolveMethod(registryMethods(), "cli.Whoami")
	if err != nil {
		t.Fatal(err)
	}
	_, err = validateRequestJSON(method, []byte(`{"notAField":true}`))
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "unknown field") {
		t.Fatalf("validation error = %v", err)
	}
}

func TestUnaryCallUsesConnectJSONAndAuthenticatedFactory(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/everstack.cli.v1.CLIService/Whoami" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q", got)
		}
		if got := r.Header.Get("Connect-Protocol-Version"); got != "1" {
			t.Errorf("Connect-Protocol-Version = %q", got)
		}
		if got := r.Header.Get("x-evs-api-key"); got != "test-api-key" {
			t.Errorf("x-evs-api-key = %q", got)
		}
		if got := r.Header.Get("x-evs-tenant-id"); got != "tenant-1" {
			t.Errorf("x-evs-tenant-id = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"userId":"user-1","email":"dev@example.com","orgId":"org-1"}`))
	}))
	defer server.Close()

	stdout, _, err := executeAPI(t, server.URL, "call", "cli.Whoami")
	if err != nil {
		t.Fatalf("api call: %v", err)
	}
	if !strings.Contains(stdout, "\"userId\": \"user-1\"") || !strings.Contains(stdout, "\n  \"email\"") {
		t.Fatalf("response was not pretty JSON:\n%s", stdout)
	}
}

func TestCallRefusesServerStreamingClearly(t *testing.T) {
	_, _, err := executeAPI(t, "", "call", "AgentsService/RunTurnStream")
	if err == nil || !strings.Contains(err.Error(), "server-streaming") || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("streaming error = %v", err)
	}
}

func TestDestructiveCallRequiresConfirmation(t *testing.T) {
	hit := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hit = true
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer server.Close()

	_, _, err := executeAPI(t, server.URL, "call", "ProvidersService/DeleteProviderConfiguration", "-d", `{"providerName":"anthropic"}`)
	if err == nil || err.Error() != "cancelled" {
		t.Fatalf("unconfirmed destructive call error = %v", err)
	}
	if hit {
		t.Fatal("destructive call reached server without confirmation")
	}

	stdout, _, err := executeAPI(t, server.URL, "--yes", "call", "ProvidersService/DeleteProviderConfiguration", "-d", `{"providerName":"anthropic"}`)
	if err != nil {
		t.Fatalf("confirmed destructive call: %v", err)
	}
	if !hit || !strings.Contains(stdout, "\"success\": true") {
		t.Fatalf("confirmed destructive call did not complete: hit=%v output=%s", hit, stdout)
	}
}

func TestDescribeIncludesShapesAndSkeleton(t *testing.T) {
	stdout, _, err := executeAPI(t, "", "describe", "providers.ConfigureProvider")
	if err != nil {
		t.Fatalf("api describe: %v", err)
	}
	for _, want := range []string{"Request:", "Response:", "provider_name:", "Example JSON request:", "providerName"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("describe output missing %q:\n%s", want, stdout)
		}
	}
}

func executeAPI(t *testing.T, apiURL string, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	baseArgs := []string{"--api-key", "test-api-key", "--tenant-id", "tenant-1", "api"}
	if apiURL != "" {
		baseArgs = append([]string{"--api-url", apiURL}, baseArgs...)
	}
	root.SetArgs(append(baseArgs, args...))
	root.SetIn(bytes.NewBuffer(nil))
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err := root.Execute()
	return stdout.String(), stderr.String(), err
}

func ambiguousMethods(t *testing.T) []methodInfo {
	t.Helper()
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:    proto.String("ambiguous.proto"),
		Package: proto.String("everstack.sample.v1"),
		Syntax:  proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{
			{Name: proto.String("LookupRequest")},
			{Name: proto.String("LookupResponse")},
		},
		Service: []*descriptorpb.ServiceDescriptorProto{
			{
				Name: proto.String("FirstService"),
				Method: []*descriptorpb.MethodDescriptorProto{{
					Name:       proto.String("Lookup"),
					InputType:  proto.String(".everstack.sample.v1.LookupRequest"),
					OutputType: proto.String(".everstack.sample.v1.LookupResponse"),
				}},
			},
			{
				Name: proto.String("SecondService"),
				Method: []*descriptorpb.MethodDescriptorProto{{
					Name:       proto.String("Lookup"),
					InputType:  proto.String(".everstack.sample.v1.LookupRequest"),
					OutputType: proto.String(".everstack.sample.v1.LookupResponse"),
				}},
			},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	methods := []methodInfo{}
	services := file.Services()
	for i := 0; i < services.Len(); i++ {
		service := services.Get(i)
		methods = append(methods, methodInfo{service: service, method: service.Methods().Get(0)})
	}
	return methods
}
