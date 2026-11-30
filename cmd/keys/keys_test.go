package keys

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	apikeyv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/api_key/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/api_key/v1/api_keyconnect"
	"github.com/spf13/cobra"
)

const oneTimeSecret = "evs-svcacct-api01-one-time-secret"

type testAPIKeyHandler struct {
	api_keyconnect.UnimplementedApiKeyServiceHandler
	deleteCalls        int
	createdPermissions *apikeyv1.ApiKeyPermissions
	updateRequest      *apikeyv1.UpdateApiKeyRequest
}

func (h *testAPIKeyHandler) CreateApiKey(
	_ context.Context,
	req *connect.Request[apikeyv1.CreateApiKeyRequest],
) (*connect.Response[apikeyv1.CreateApiKeyResponse], error) {
	h.createdPermissions = req.Msg.Permissions
	return connect.NewResponse(&apikeyv1.CreateApiKeyResponse{ApiKey: &apikeyv1.ApiKey{
		Id:   "key-created",
		Name: req.Msg.GetName(),
		Type: apikeyv1.ApiKeyType_API_KEY_TYPE_ORG,
		Hash: oneTimeSecret,
	}}), nil
}

func (h *testAPIKeyHandler) ListApiKeys(
	context.Context,
	*connect.Request[apikeyv1.ListApiKeysRequest],
) (*connect.Response[apikeyv1.ListApiKeysResponse], error) {
	return connect.NewResponse(&apikeyv1.ListApiKeysResponse{ApiKeys: []*apikeyv1.ApiKey{
		{Id: "key-1", Name: "first", Type: apikeyv1.ApiKeyType_API_KEY_TYPE_ORG, SensitiveId: "evs-...1111"},
		{Id: "key-2", Name: "second", Type: apikeyv1.ApiKeyType_API_KEY_TYPE_USER, SensitiveId: "evs-...2222"},
	}}), nil
}

func (h *testAPIKeyHandler) DeleteApiKey(
	context.Context,
	*connect.Request[apikeyv1.DeleteApiKeyRequest],
) (*connect.Response[apikeyv1.DeleteApiKeyResponse], error) {
	h.deleteCalls++
	return connect.NewResponse(&apikeyv1.DeleteApiKeyResponse{Success: true, Message: "revoked"}), nil
}

func TestCreatePrintsSecretExactlyOnce(t *testing.T) {
	handler := &testAPIKeyHandler{}
	server := newAPIKeyServer(t, handler)

	for _, test := range []struct {
		name string
		args []string
	}{
		{name: "table", args: []string{"create", "deploy-key"}},
		{name: "json", args: []string{"-o", "json", "create", "deploy-key"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			out, err := executeKeys(t, server.URL, test.args...)
			if err != nil {
				t.Fatalf("create error = %v", err)
			}
			if got := strings.Count(out, oneTimeSecret); got != 1 {
				t.Fatalf("secret appeared %d times, want exactly once\noutput:\n%s", got, out)
			}
			if !strings.Contains(out, "will not be shown again") {
				t.Fatalf("output missing one-time warning:\n%s", out)
			}
			if test.name == "json" {
				var result map[string]any
				if err := json.Unmarshal([]byte(out), &result); err != nil {
					t.Fatalf("decode JSON output: %v\n%s", err, out)
				}
				if result["secret"] != oneTimeSecret {
					t.Fatalf("JSON secret = %v", result["secret"])
				}
			}
		})
	}
}

func TestListSupportsTableAndJSON(t *testing.T) {
	handler := &testAPIKeyHandler{}
	server := newAPIKeyServer(t, handler)

	table, err := executeKeys(t, server.URL, "list")
	if err != nil {
		t.Fatalf("table list error = %v", err)
	}
	for _, want := range []string{"ID", "NAME", "TYPE", "first", "second"} {
		if !strings.Contains(table, want) {
			t.Fatalf("table output missing %q:\n%s", want, table)
		}
	}

	jsonOut, err := executeKeys(t, server.URL, "-o", "json", "list")
	if err != nil {
		t.Fatalf("JSON list error = %v", err)
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &items); err != nil {
		t.Fatalf("decode JSON output: %v\n%s", err, jsonOut)
	}
	if len(items) != 2 || items[0]["name"] != "first" || items[1]["name"] != "second" {
		t.Fatalf("JSON items = %#v", items)
	}
	if strings.Contains(jsonOut, "hash") || strings.Contains(jsonOut, oneTimeSecret) {
		t.Fatalf("list output exposed secret material:\n%s", jsonOut)
	}
}

func TestRevokeHonorsYes(t *testing.T) {
	handler := &testAPIKeyHandler{}
	server := newAPIKeyServer(t, handler)
	out, err := executeKeys(t, server.URL, "--yes", "revoke", "key-1")
	if err != nil {
		t.Fatalf("revoke error = %v", err)
	}
	if handler.deleteCalls != 1 {
		t.Fatalf("DeleteApiKey calls = %d, want 1", handler.deleteCalls)
	}
	if !strings.Contains(out, "Revoked API key") {
		t.Fatalf("revoke output = %q", out)
	}
}

func newAPIKeyServer(t *testing.T, handler api_keyconnect.ApiKeyServiceHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := api_keyconnect.NewApiKeyServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func executeKeys(t *testing.T, apiURL string, args ...string) (string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_TENANT_ID", "")
	t.Setenv("EVS_OUTPUT", "")

	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test-key", "keys"}, args...))
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stdout)
	err := root.ExecuteContext(context.Background())
	return stdout.String(), err
}

func (h *testAPIKeyHandler) UpdateApiKey(_ context.Context, req *connect.Request[apikeyv1.UpdateApiKeyRequest]) (*connect.Response[apikeyv1.UpdateApiKeyResponse], error) {
	h.updateRequest = req.Msg
	return connect.NewResponse(&apikeyv1.UpdateApiKeyResponse{ApiKey: &apikeyv1.ApiKey{Id: req.Msg.Id, Name: req.Msg.GetName(), Permissions: req.Msg.Permissions}}), nil
}
func TestPermissionFlagsAndOmittedUpdate(t *testing.T) {
	h := &testAPIKeyHandler{}
	server := newAPIKeyServer(t, h)
	_, err := executeKeys(t, server.URL, "create", "restricted", "--permissions", "restricted", "--scope", "models.read,inference.write")
	if err != nil || h.createdPermissions.GetMode() != apikeyv1.ApiKeyPermissionMode_API_KEY_PERMISSION_MODE_RESTRICTED || len(h.createdPermissions.GetScopes()) != 2 {
		t.Fatalf("create: %v %+v", err, h.createdPermissions)
	}
	_, err = executeKeys(t, server.URL, "update", "first", "--name", "renamed")
	if err != nil || h.updateRequest == nil || h.updateRequest.Permissions != nil {
		t.Fatalf("rename changed permissions: %v %+v", err, h.updateRequest)
	}
	_, err = executeKeys(t, server.URL, "update", "first", "--permissions", "read-only")
	if err != nil || h.updateRequest.Name != nil || h.updateRequest.Permissions.GetMode() != apikeyv1.ApiKeyPermissionMode_API_KEY_PERMISSION_MODE_READ_ONLY {
		t.Fatalf("policy changed name: %v %+v", err, h.updateRequest)
	}
}
