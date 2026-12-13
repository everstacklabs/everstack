package serve

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	"github.com/everstacklabs/everstack/internal/enterprise"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
)

// Use the caller's original context, as startGatewayServer does after startAPI
// returns. A middleware-only test with an enriched context misses this bug.
func TestListenAndServeCookieEntryPolicyPool(t *testing.T) {

	for _, mode := range []string{"enforce", "shadow"} {
		t.Run(mode, func(t *testing.T) {
			e := sessionlivetest.NewPlatform(t)
			org, instance, workspace := uuid.New(), uuid.New(), uuid.New()
			e.AddOrgMembership(t, org, "owner")
			e.Exec(t, `INSERT INTO everstack.workspaces(id,organization_id,slug,name,gateway_url) VALUES($1,$2,'entry','Entry','https://instance.test')`, workspace, org)
			host := "entry-" + strings.ReplaceAll(instance.String(), "-", "")[26:] + ".example.test"
			e.Exec(t, `INSERT INTO everstack.managed_instances(id,organization_id,workspace_id,slug,gateway_url,version)
 VALUES($1,$2,$3,'entry',$4,'test')`, instance, org, workspace, "https://"+host)
			e.Exec(t, `INSERT INTO everstack.tenant_config(instance_id,organization_id,workspace_id,slug,org_slug,schema_name,gateway_url) VALUES($1,$2,$3,'entry','org',$4,$5)`, instance, org, workspace, "tenant_"+instance.String()[:8], "https://"+host)
			token := e.LegacySession(t)
			prevDB, prevManaged := cookieSessionAuthDB, enterprise.ManagedGateway()
			cookieSessionAuthDB = e.DB
			enterprise.SetManagedGateway(true)
			t.Cleanup(func() { cookieSessionAuthDB = prevDB; enterprise.SetManagedGateway(prevManaged) })

			t.Setenv("EVS_ACCESS_ENTRY_MODE", mode)
			oldHooks := logrus.StandardLogger().ReplaceHooks(make(logrus.LevelHooks))
			hook := logtest.NewGlobal()
			t.Cleanup(func() { logrus.StandardLogger().ReplaceHooks(oldHooks) })
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			port := l.Addr().(*net.TCPAddr).Port
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			router := mux.NewRouter()
			authed := make(chan bool, 2)
			router.HandleFunc("/api/test", func(w http.ResponseWriter, r *http.Request) {
				authed <- contextkeys.IsTenantAuthenticated(r.Context())
			})
			ctx, cancel := context.WithCancel(context.Background())
			runtime := &GatewayAPIRuntime{entryPolicyDB: e.DB}
			done := make(chan error, 1)
			go func() {
				done <- listenAndServe(ctx, router, uint16(port), 0, nil, make(chan os.Signal), runtime.managedStorageDefaults, runtime.entryPolicyDB)
			}()
			t.Cleanup(func() {
				cancel()
				select {
				case err := <-done:
					if err != nil {
						t.Error(err)
					}
				case <-time.After(10 * time.Second):
					t.Error("listener did not stop")
				}
			})
			client := &http.Client{Timeout: 2 * time.Second}
			t.Cleanup(client.CloseIdleConnections)
			request := func() bool {
				t.Helper()
				var resp *http.Response
				var err error
				for i := 0; i < 50; i++ {
					req, reqErr := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("http://127.0.0.1:%d/api/test", port), nil)
					if reqErr != nil {
						t.Fatal(reqErr)
					}
					req.Host = host
					req.AddCookie(&http.Cookie{Name: "everstack_session", Value: token})
					resp, err = client.Do(req)
					if err == nil {
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("status=%d", resp.StatusCode)
				}
				select {
				case got := <-authed:
					return got
				case <-time.After(time.Second):
					t.Fatal("handler not reached")
					return false
				}
			}
			if !request() {
				t.Error("platform owner was not tenant-authenticated")
			}
			if mode == "shadow" {
				// Join the same policy flight before inspecting its asynchronous log.
				t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
				if !request() {
					t.Error("platform owner's shadow policy load did not allow entry")
				}
			}
			for _, entry := range hook.AllEntries() {
				if entry.Message == "access entry: user would be denied" {
					t.Errorf("unexpected owner entry denial log: %s %v", entry.Message, entry.Data)
				}
			}
		})
	}
}

func TestGatewayServerCarriesEntryPolicyPool(t *testing.T) {
	for file, required := range map[string]string{
		"start_api.go":    "runtime.entryPolicyDB = retentionPolicyDB",
		"start_server.go": "shutdown, runtime.managedStorageDefaults, runtime.entryPolicyDB)",
	} {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(source), required) {
			t.Errorf("%s missing explicit startup policy-pool handoff: %s", file, required)
		}
	}
}
