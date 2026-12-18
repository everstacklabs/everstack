package auth

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1/cliconnect"
)

func TestWhoamiUsesGlobalFlags(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	_, handler := cliconnect.NewCLIServiceHandler(loginCLIHandler{t: t, apiKey: "fixture-key"})
	server := httptest.NewServer(handler)
	defer server.Close()
	cmd := New()
	cmdutil.AddGlobalFlags(cmd)
	cmd.SetArgs([]string{"whoami", "--api-url", server.URL, "--api-key", "fixture-key", "-o", "json"})
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var who map[string]string
	if json.Unmarshal(out.Bytes(), &who) != nil || who["user_id"] != "user-1" || who["endpoint"] != server.URL || strings.Contains(out.String(), "fixture-key") {
		t.Fatalf("unexpected identity output %q", out.String())
	}
}
