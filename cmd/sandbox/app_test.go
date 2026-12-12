package sandbox_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/cmd/sandbox"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/spf13/cobra"
)

func TestSandboxAppCLI(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sandbox/instances/sandbox-1/app" {
			t.Errorf("wrong path %s", r.URL.Path)
		}
		calls = append(calls, r.Method)
		if r.Method == "POST" {
			var data map[string]any
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil || len(data) != 4 || data["public"] != true || data["keep_running"] != true || data["health_path"] != "/ready" || data["port"] != float64(3000) {
				t.Errorf("wrong request %+v %v", data, err)
			}
		}
		fmt.Fprint(w, `{"url":"https://app.example","published":true,"revision":2,"port":3000}`)
	}))
	defer srv.Close()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", srv.URL)
	t.Setenv("EVS_API_KEY", "test-key")
	t.Setenv("EVS_TENANT_ID", "tenant")
	run := func(verb string, args ...string) (string, error) {
		root := &cobra.Command{Use: "evs", SilenceErrors: true, SilenceUsage: true}
		cmdutil.AddGlobalFlags(root)
		root.AddCommand(sandbox.New())
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs(append([]string{"sandbox", "app", verb, "sandbox-1"}, args...))
		err := root.Execute()
		return out.String(), err
	}
	if _, err := run("deploy", "--port", "3000"); err == nil || len(calls) != 0 {
		t.Fatal("published without --public")
	}
	if out, err := run("deploy", "--port", "3000", "--public", "--keep-running", "--health-path", "/ready"); err != nil || !strings.Contains(out, "https://app.example") {
		t.Fatalf("deploy: %s %v", out, err)
	}
	if out, err := run("status", "-o", "json"); err != nil || !json.Valid([]byte(out)) {
		t.Fatalf("status: %s %v", out, err)
	}
	if _, err := run("unpublish"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(calls, ",") != "POST,GET,DELETE" {
		t.Error(calls)
	}
}

func TestAppProcessCommands(t *testing.T) {
	for _, tc := range []struct {
		verb       string
		args, want []string
	}{
		{"start", []string{"--", "npm", "start"}, []string{"systemd-run", "--uid=sandbox", "--property=Restart=always", "--setenv=PORT=3000", "--working-directory=/workspace", "'npm' 'start'"}},
		{"logs", nil, []string{"journalctl", "--no-pager"}},
		{"stop", nil, []string{"systemctl", "stop"}},
	} {
		t.Run(tc.verb, func(t *testing.T) {
			fake := &processServer{t: t, execResponse: map[string]interface{}{"exit_code": 0, "stdout": "ok"}}
			server := httptest.NewServer(http.HandlerFunc(fake.handler))
			defer server.Close()
			t.Setenv("HOME", t.TempDir())
			t.Setenv("EVS_API_URL", server.URL)
			t.Setenv("EVS_API_KEY", "test-key")
			t.Setenv("EVS_TENANT_ID", "tenant")
			root := &cobra.Command{Use: "evs", SilenceErrors: true, SilenceUsage: true}
			cmdutil.AddGlobalFlags(root)
			root.AddCommand(sandbox.New())
			root.SetArgs(append([]string{"sandbox", "app", tc.verb, "sandbox-1", "--port", "3000"}, tc.args...))
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			calls := fake.snapshotRequests()
			if len(calls) != 3 || calls[2].method != "DELETE" {
				t.Fatal("expected process session, exec, cleanup")
			}
			cmd, _ := calls[1].body["command"].(string)
			for _, arg := range append(tc.want, "evs-app-3000.service") {
				if !strings.Contains(cmd, arg) {
					t.Errorf("missing %s in %s", arg, cmd)
				}
			}
		})
	}
}
