package everstack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"testing"
)

const (
	samplingCreateFixture = `{
  "rule": {
    "id": "5b944352-138d-450e-84f9-c61975516b4e",
    "tenant_id": "00000000-0000-0000-0000-0000000000aa",
    "name": "probe-rule",
    "description": "probe",
    "filter_predicate": {
      "model": "gpt-4o"
    },
    "sample_rate": 0.25,
    "lookback_seconds": 600,
    "interval_seconds": 300,
    "created_at": "2026-11-24T11:35:33.918251Z",
    "updated_at": "2026-11-24T11:35:33.918251Z"
  }
}`
	samplingGetFixture = `{
  "rule": {
    "id": "5b944352-138d-450e-84f9-c61975516b4e",
    "tenant_id": "00000000-0000-0000-0000-0000000000aa",
    "name": "probe-rule",
    "description": "probe",
    "filter_predicate": {
      "model": "gpt-4o"
    },
    "sample_rate": 0.25,
    "lookback_seconds": 600,
    "interval_seconds": 300,
    "created_at": "2026-11-24T11:35:33.918251Z",
    "updated_at": "2026-11-24T11:35:33.918251Z"
  }
}`
	samplingUpdateFixture = `{
  "rule": {
    "id": "5b944352-138d-450e-84f9-c61975516b4e",
    "tenant_id": "00000000-0000-0000-0000-0000000000aa",
    "name": "probe-rule",
    "description": "probe",
    "filter_predicate": {
      "model": "gpt-4o"
    },
    "sample_rate": 0.5,
    "lookback_seconds": 600,
    "interval_seconds": 300,
    "enabled": true,
    "created_at": "2026-11-24T11:35:33.918251Z",
    "updated_at": "2026-11-24T11:35:33.976778Z"
  }
}`
	samplingListFixture = `{
  "rules": [
    {
      "id": "5b944352-138d-450e-84f9-c61975516b4e",
      "tenant_id": "00000000-0000-0000-0000-0000000000aa",
      "name": "probe-rule",
      "description": "probe",
      "filter_predicate": {
        "model": "gpt-4o"
      },
      "sample_rate": 0.5,
      "lookback_seconds": 600,
      "interval_seconds": 300,
      "enabled": true,
      "created_at": "2026-11-24T11:35:33.918251Z",
      "updated_at": "2026-11-24T11:35:33.976778Z"
    }
  ],
  "total": 1
}`
	samplingRunFixture    = "{\n  \"error\": \"rule has no scorer_config_ids \u2014 nothing to do\"\n}"
	samplingDeleteFixture = `{
  "success": true
}`
	samplingNotFoundFixture = `{
  "code": 5,
  "message": "not_found: sql: no rows in result set"
}`
	generateScorerFixture = `{
  "suggested_name": "source-citation",
  "prompt": "Return true when the answer cites a source.",
  "data_type": "BOOLEAN",
  "suggested_categories": [],
  "notes": "No issues."
}`
)

func TestEvalSamplingRulesTier2(t *testing.T) {
	ctx := context.Background()
	ruleID := "rule /one"
	escapedRuleID := "rule%20%2Fone"

	t.Run("create strips tenant fields and returns rule", func(t *testing.T) {
		body := map[string]any{
			"name":            "probe-rule",
			"description":     "probe",
			"filterPredicate": map[string]any{"model": "gpt-4o"},
			"sampleRate":      0.25,
			"lookbackSeconds": 600,
			"intervalSeconds": 300,
			"enabled":         false,
			"tenant_id":       "bad",
			"tenantId":        "also-bad",
		}
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "POST", "/v1/sampling-eval-rules", `{"description":"probe","enabled":false,"filterPredicate":{"model":"gpt-4o"},"intervalSeconds":300,"lookbackSeconds":600,"name":"probe-rule","sampleRate":0.25}`)
			fmt.Fprint(w, samplingCreateFixture)
		})
		rule, err := client.Evaluations.SamplingRules.Create(ctx, body)
		if err != nil || rule["id"] != "5b944352-138d-450e-84f9-c61975516b4e" {
			t.Fatalf("rule = %#v, error = %v", rule, err)
		}
		if _, ok := rule["enabled"]; ok {
			t.Fatal("proto3 omitted enabled field was synthesized")
		}
		if body["tenant_id"] != "bad" || body["tenantId"] != "also-bad" {
			t.Fatalf("caller body mutated: %#v", body)
		}
	})

	t.Run("get returns recorded not found error", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "GET", "/v1/sampling-eval-rules/"+escapedRuleID, "")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, samplingNotFoundFixture)
		})
		_, err := client.Evaluations.SamplingRules.Get(ctx, ruleID)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound || apiErr.Code != "5" {
			t.Fatalf("error = %T %v", err, err)
		}
	})

	t.Run("get escapes id and returns rule", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "GET", "/v1/sampling-eval-rules/"+escapedRuleID, "")
			fmt.Fprint(w, samplingGetFixture)
		})
		rule, err := client.Evaluations.SamplingRules.Get(ctx, ruleID)
		if err != nil || rule["name"] != "probe-rule" {
			t.Fatalf("rule = %#v, error = %v", rule, err)
		}
	})

	t.Run("update escapes id and returns rule", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "PATCH", "/v1/sampling-eval-rules/"+escapedRuleID, `{"enabled":true,"sampleRate":0.5}`)
			fmt.Fprint(w, samplingUpdateFixture)
		})
		rule, err := client.Evaluations.SamplingRules.Update(ctx, ruleID, map[string]any{"sampleRate": 0.5, "enabled": true})
		if err != nil || rule["enabled"] != true || rule["sample_rate"] != 0.5 {
			t.Fatalf("rule = %#v, error = %v", rule, err)
		}
	})

	t.Run("list returns recorded body", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "POST", "/v1/sampling-eval-rules/list", `{"limit":10}`)
			fmt.Fprint(w, samplingListFixture)
		})
		result, err := client.Evaluations.SamplingRules.List(ctx, map[string]any{"limit": 10})
		if err != nil || result["total"] != float64(1) {
			t.Fatalf("result = %#v, error = %v", result, err)
		}
	})

	t.Run("list nil sends empty object", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "POST", "/v1/sampling-eval-rules/list", `{}`)
			fmt.Fprint(w, samplingListFixture)
		})
		if _, err := client.Evaluations.SamplingRules.List(ctx, nil); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("run now returns a normal error field", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "POST", "/v1/sampling-eval-rules/"+escapedRuleID+"/run", `{}`)
			fmt.Fprint(w, samplingRunFixture)
		})
		result, err := client.Evaluations.SamplingRules.RunNow(ctx, ruleID)
		if err != nil || result["error"] != "rule has no scorer_config_ids \u2014 nothing to do" {
			t.Fatalf("result = %#v, error = %v", result, err)
		}
	})

	t.Run("delete accepts recorded body", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "DELETE", "/v1/sampling-eval-rules/"+escapedRuleID, "")
			fmt.Fprint(w, samplingDeleteFixture)
		})
		if err := client.Evaluations.SamplingRules.Delete(ctx, ruleID); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("generate scorer returns proto-shaped response", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "POST", "/v1/scorers/generate", `{"dataType":"boolean","examples":[{"input":"q","label":"true","output":"a [1]"}],"intent":"Score 1 if the answer cites a source, else 0"}`)
			fmt.Fprint(w, generateScorerFixture)
		})
		result, err := client.Evaluations.GenerateScorer(ctx, map[string]any{
			"intent":   "Score 1 if the answer cites a source, else 0",
			"dataType": "boolean",
			"examples": []map[string]string{{"input": "q", "output": "a [1]", "label": "true"}},
		})
		if err != nil || result["suggested_name"] != "source-citation" || result["data_type"] != "BOOLEAN" {
			t.Fatalf("result = %#v, error = %v", result, err)
		}
	})
}

func TestTier2ResourceRoutes(t *testing.T) {
	ctx := context.Background()
	listParams := url.Values{"limit": {"2"}, "tenantId": {"bad"}}
	body := map[string]any{"name": "value"}

	type routeCase struct {
		name      string
		method    string
		path      string
		query     string
		body      string
		call      func(*Client) (map[string]any, error)
		errorOnly bool
	}
	cases := []routeCase{
		{
			name: "traces get spans", method: "POST", path: "/v1/traces/spans", body: `{"traceId":"trace /one"}`,
			call: func(c *Client) (map[string]any, error) { return c.Traces.GetSpans(ctx, "trace /one") },
		},
		{
			name: "traces list rich", method: "POST", path: "/v1/traces/rich/list", body: `{"limit":2}`,
			call: func(c *Client) (map[string]any, error) {
				return c.Traces.ListRich(ctx, map[string]any{"limit": 2, "tenant_id": "bad"})
			},
		},
		{
			name: "traces analytics", method: "POST", path: "/v1/traces/analytics", body: `{"limit":2}`,
			call: func(c *Client) (map[string]any, error) {
				return c.Traces.GetAnalytics(ctx, map[string]any{"limit": 2, "tenantId": "bad"})
			},
		},
		{
			name: "traces performance breakdown", method: "POST", path: "/v1/traces/performance", body: `{"traceId":"trace-1"}`,
			call: func(c *Client) (map[string]any, error) {
				return c.Traces.Performance.Breakdown(ctx, map[string]any{"traceId": "trace-1"})
			},
		},
		{
			name: "traces performance utilization", method: "POST", path: "/v1/traces/resources", body: `{"traceId":"trace-1"}`,
			call: func(c *Client) (map[string]any, error) {
				return c.Traces.Performance.Utilization(ctx, map[string]any{"traceId": "trace-1"})
			},
		},
		{
			name: "agents import opencode", method: "POST", path: "/v1/agents/import/opencode", body: `{"name":"value"}`,
			call: func(c *Client) (map[string]any, error) { return c.Agents.ImportFromOpencode(ctx, body) },
		},
		{
			name: "agents export opencode", method: "GET", path: "/v1/agents/id%20%2Fone/export/opencode",
			call: func(c *Client) (map[string]any, error) { return c.Agents.ExportToOpencode(ctx, "id /one") },
		},
		{
			name: "sandboxes recreate", method: "POST", path: "/v1/sandbox/recreate", body: `{"name":"value"}`,
			call: func(c *Client) (map[string]any, error) { return c.Agents.Sandboxes.Recreate(ctx, body) },
		},
		{
			name: "sandboxes stats", method: "GET", path: "/v1/sandbox/id%20%2Fone/stats",
			call: func(c *Client) (map[string]any, error) { return c.Agents.Sandboxes.GetStats(ctx, "id /one") },
		},
		{
			name: "sandboxes executions", method: "GET", path: "/v1/sandbox/id%20%2Fone/executions", query: "limit=2",
			call: func(c *Client) (map[string]any, error) {
				return c.Agents.Sandboxes.ListExecutions(ctx, "id /one", listParams)
			},
		},
		{
			name: "sandboxes events", method: "GET", path: "/v1/sandbox/id%20%2Fone/events", query: "limit=2",
			call: func(c *Client) (map[string]any, error) {
				return c.Agents.Sandboxes.ListEvents(ctx, "id /one", listParams)
			},
		},
		{
			name: "sandboxes templates", method: "GET", path: "/v1/sandbox/templates", query: "limit=2",
			call: func(c *Client) (map[string]any, error) { return c.Agents.Sandboxes.ListTemplates(ctx, listParams) },
		},
		{
			name: "sandboxes template", method: "GET", path: "/v1/sandbox/templates/id%20%2Fone",
			call: func(c *Client) (map[string]any, error) { return c.Agents.Sandboxes.GetTemplate(ctx, "id /one") },
		},
		{
			name: "sandboxes expose port", method: "POST", path: "/v1/sandbox/id%20%2Fone/ports", body: `{"name":"value"}`,
			call: func(c *Client) (map[string]any, error) { return c.Agents.Sandboxes.ExposePort(ctx, "id /one", body) },
		},
		{
			name: "sandboxes unexpose port", method: "DELETE", path: "/v1/sandbox/id%20%2Fone/ports/8080", errorOnly: true,
			call: func(c *Client) (map[string]any, error) {
				return nil, c.Agents.Sandboxes.UnexposePort(ctx, "id /one", 8080)
			},
		},
		{
			name: "sandboxes exposed ports", method: "GET", path: "/v1/sandbox/id%20%2Fone/ports",
			call: func(c *Client) (map[string]any, error) { return c.Agents.Sandboxes.ListExposedPorts(ctx, "id /one") },
		},
		{
			name: "sandboxes detect ports", method: "GET", path: "/v1/sandbox/id%20%2Fone/ports/detect",
			call: func(c *Client) (map[string]any, error) {
				return c.Agents.Sandboxes.DetectListeningPorts(ctx, "id /one")
			},
		},
		{
			name: "sandboxes spawn tree", method: "GET", path: "/v1/agents/spawn-trees/id%20%2Fone",
			call: func(c *Client) (map[string]any, error) { return c.Agents.Sandboxes.GetSpawnTree(ctx, "id /one") },
		},
		{
			name: "sandboxes spawn nodes", method: "GET", path: "/v1/agents/sessions/id%20%2Fone/spawn-nodes", query: "limit=2",
			call: func(c *Client) (map[string]any, error) {
				return c.Agents.Sandboxes.ListSpawnNodes(ctx, "id /one", listParams)
			},
		},
		{
			name: "sandboxes update auto intervals", method: "POST", path: "/v1/sandbox/instances/id%20%2Fone/auto-intervals", body: `{"autoArchiveInterval":60,"autoStopInterval":15}`,
			call: func(c *Client) (map[string]any, error) {
				return c.Agents.Sandboxes.UpdateAutoIntervals(ctx, "id /one", map[string]any{"autoStopInterval": 15, "autoArchiveInterval": 60})
			},
		},
		{
			name: "sandboxes start", method: "POST", path: "/v1/sandbox/instances/id%20%2Fone/start",
			call: func(c *Client) (map[string]any, error) { return c.Agents.Sandboxes.Start(ctx, "id /one") },
		},
		{
			name: "sandboxes archive", method: "POST", path: "/v1/sandbox/instances/id%20%2Fone/archive",
			call: func(c *Client) (map[string]any, error) { return c.Agents.Sandboxes.Archive(ctx, "id /one") },
		},
		{
			name: "sandboxes delete", method: "DELETE", path: "/v1/sandbox/instances/id%20%2Fone", errorOnly: true,
			call: func(c *Client) (map[string]any, error) { return nil, c.Agents.Sandboxes.Delete(ctx, "id /one") },
		},
		{
			name: "sandboxes recover", method: "POST", path: "/v1/sandbox/instances/id%20%2Fone/recover",
			call: func(c *Client) (map[string]any, error) { return c.Agents.Sandboxes.Recover(ctx, "id /one") },
		},
		{
			name: "memories setup", method: "POST", path: "/v1/agents/memory/setup", body: `{"name":"value"}`,
			call: func(c *Client) (map[string]any, error) { return c.Agents.Memories.Setup(ctx, body) },
		},
		{
			name: "deployments create key", method: "POST", path: "/v1/deployments/id%20%2Fone/keys", body: `{"name":"value"}`,
			call: func(c *Client) (map[string]any, error) { return c.Agents.Deployments.CreateKey(ctx, "id /one", body) },
		},
		{
			name: "deployments list keys", method: "GET", path: "/v1/deployments/id%20%2Fone/keys",
			call: func(c *Client) (map[string]any, error) { return c.Agents.Deployments.ListKeys(ctx, "id /one") },
		},
		{
			name: "deployments revoke key", method: "DELETE", path: "/v1/deployments/keys/id%20%2Fone", errorOnly: true,
			call: func(c *Client) (map[string]any, error) { return nil, c.Agents.Deployments.RevokeKey(ctx, "id /one") },
		},
		{
			name: "deployments invocations", method: "GET", path: "/v1/deployments/id%20%2Fone/invocations", query: "limit=2",
			call: func(c *Client) (map[string]any, error) {
				return c.Agents.Deployments.ListInvocations(ctx, "id /one", listParams)
			},
		},
		{
			name: "triggers test", method: "POST", path: "/v1/agent-triggers/id%20%2Fone/test", body: `{"name":"value"}`,
			call: func(c *Client) (map[string]any, error) { return c.Agents.Triggers.Test(ctx, "id /one", body) },
		},
		{
			name: "triggers executions", method: "GET", path: "/v1/agent-triggers/id%20%2Fone/executions", query: "limit=2",
			call: func(c *Client) (map[string]any, error) {
				return c.Agents.Triggers.ListExecutions(ctx, "id /one", listParams)
			},
		},
		{
			name: "crons create", method: "POST", path: "/v1/sandbox/crons", body: `{"name":"value"}`,
			call: func(c *Client) (map[string]any, error) { return c.Agents.Crons.Create(ctx, body) },
		},
		{
			name: "crons update", method: "PATCH", path: "/v1/sandbox/crons/id%20%2Fone", body: `{"name":"value"}`,
			call: func(c *Client) (map[string]any, error) { return c.Agents.Crons.Update(ctx, "id /one", body) },
		},
		{
			name: "crons delete", method: "DELETE", path: "/v1/sandbox/crons/id%20%2Fone", errorOnly: true,
			call: func(c *Client) (map[string]any, error) { return nil, c.Agents.Crons.Delete(ctx, "id /one") },
		},
		{
			name: "crons list", method: "GET", path: "/v1/sandbox/crons", query: "limit=2",
			call: func(c *Client) (map[string]any, error) { return c.Agents.Crons.List(ctx, listParams) },
		},
		{
			name: "webhooks create", method: "POST", path: "/v1/sandbox/webhooks", body: `{"name":"value"}`,
			call: func(c *Client) (map[string]any, error) { return c.Agents.Webhooks.Create(ctx, body) },
		},
		{
			name: "webhooks delete", method: "DELETE", path: "/v1/sandbox/webhooks/id%20%2Fone", errorOnly: true,
			call: func(c *Client) (map[string]any, error) { return nil, c.Agents.Webhooks.Delete(ctx, "id /one") },
		},
		{
			name: "webhooks list", method: "GET", path: "/v1/sandbox/webhooks", query: "limit=2",
			call: func(c *Client) (map[string]any, error) { return c.Agents.Webhooks.List(ctx, listParams) },
		},
		{
			name: "webhooks trigger history", method: "GET", path: "/v1/sandbox/triggers", query: "limit=2",
			call: func(c *Client) (map[string]any, error) { return c.Agents.Webhooks.ListTriggerHistory(ctx, listParams) },
		},
		{
			name: "github installations", method: "GET", path: "/v1/integrations/github/installations",
			call: func(c *Client) (map[string]any, error) { return c.Agents.GitHub.ListInstallations(ctx) },
		},
		{
			name: "github remove installation", method: "DELETE", path: "/v1/integrations/github/installations/id%20%2Fone", errorOnly: true,
			call: func(c *Client) (map[string]any, error) {
				return nil, c.Agents.GitHub.RemoveInstallation(ctx, "id /one")
			},
		},
		{
			name: "github link installation", method: "POST", path: "/v1/integrations/github/installations/link", body: `{"name":"value"}`,
			call: func(c *Client) (map[string]any, error) { return c.Agents.GitHub.LinkInstallation(ctx, body) },
		},
		{
			name: "github repositories", method: "GET", path: "/v1/integrations/github/installations/id%20%2Fone/repos",
			call: func(c *Client) (map[string]any, error) { return c.Agents.GitHub.ListRepositories(ctx, "id /one") },
		},
		{
			name: "github branches", method: "GET", path: "/v1/integrations/github/installations/id%20%2Fone/repos/owner%20%2Fone/repo%20%2Fone/branches",
			call: func(c *Client) (map[string]any, error) {
				return c.Agents.GitHub.ListBranches(ctx, "id /one", "owner /one", "repo /one")
			},
		},
		{
			name: "ssh keys add", method: "POST", path: "/v1/settings/ssh-keys", body: `{"name":"value"}`,
			call: func(c *Client) (map[string]any, error) { return c.Agents.SSHKeys.Add(ctx, body) },
		},
		{
			name: "ssh keys list", method: "GET", path: "/v1/settings/ssh-keys",
			call: func(c *Client) (map[string]any, error) { return c.Agents.SSHKeys.List(ctx) },
		},
		{
			name: "ssh keys delete", method: "DELETE", path: "/v1/settings/ssh-keys/id%20%2Fone", errorOnly: true,
			call: func(c *Client) (map[string]any, error) { return nil, c.Agents.SSHKeys.Delete(ctx, "id /one") },
		},
		{
			name: "ssh grant access", method: "POST", path: "/v1/sandbox/id%20%2Fone/ssh/access", body: `{"name":"value"}`,
			call: func(c *Client) (map[string]any, error) {
				return c.Agents.SSHKeys.GrantSandboxAccess(ctx, "id /one", body)
			},
		},
		{
			name: "ssh revoke access", method: "DELETE", path: "/v1/sandbox/id%20%2Fone/ssh/access/user%20%2Fone", errorOnly: true,
			call: func(c *Client) (map[string]any, error) {
				return nil, c.Agents.SSHKeys.RevokeSandboxAccess(ctx, "id /one", "user /one")
			},
		},
		{
			name: "ssh sandbox info", method: "GET", path: "/v1/sandbox/id%20%2Fone/ssh/info",
			call: func(c *Client) (map[string]any, error) { return c.Agents.SSHKeys.GetSandboxInfo(ctx, "id /one") },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
				assertRequest(t, r, tc.method, tc.path, tc.body)
				if r.URL.RawQuery != tc.query {
					t.Fatalf("query = %q, want %q", r.URL.RawQuery, tc.query)
				}
				fmt.Fprint(w, `{"ok":true}`)
			})
			result, err := tc.call(client)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.errorOnly && !reflect.DeepEqual(result, map[string]any{"ok": true}) {
				t.Fatalf("result = %#v", result)
			}
		})
	}
	if listParams.Get("tenantId") != "bad" {
		t.Fatalf("caller query mutated: %#v", listParams)
	}
}

func TestTier2TenantFieldsAreStrippedFromStreams(t *testing.T) {
	body := map[string]any{"prompt": "hello", "tenant_id": "bad", "tenantId": "also-bad"}
	client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequest(t, r, "POST", "/v1/stream", `{"prompt":"hello"}`)
		fmt.Fprint(w, `{}`)
	})
	stream, err := client.transport.StreamRaw(context.Background(), "POST", "/v1/stream", body)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	if body["tenant_id"] != "bad" || body["tenantId"] != "also-bad" {
		t.Fatalf("caller body mutated: %#v", body)
	}
}

func TestNilMapBodySendsNoBody(t *testing.T) {
	var got []byte
	srv := newMockServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			got, _ = io.ReadAll(r.Body)
		}
		fmt.Fprint(w, `{}`)
	}))
	defer srv.Close()
	c := NewClient("key", WithBaseURL(srv.URL), WithHTTPClient(srv.client))
	if _, err := c.Traces.ListRich(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("body = %q, want empty", got)
	}
}
