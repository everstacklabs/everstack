package everstack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"testing"
)

func TestTier3IdentityChannelsAndIssuesRoutes(t *testing.T) {
	ctx := context.Background()
	id := "id /one"
	escapedID := "id%20%2Fone"

	type routeCase struct {
		name   string
		method string
		path   string
		query  string
		body   string
		call   func(*Client) (map[string]any, error)
	}
	cases := []routeCase{
		{
			name: "identity whoami", method: "GET", path: "/v1/cli/whoami",
			call: func(c *Client) (map[string]any, error) { return c.Identity.Whoami(ctx) },
		},
		{
			name: "channels create", method: "POST", path: "/v1/channels", body: `{"name":"support","platform":"SLACK"}`,
			call: func(c *Client) (map[string]any, error) {
				return c.Channels.Create(ctx, map[string]any{"name": "support", "platform": "SLACK", "tenant_id": "bad"})
			},
		},
		{
			name: "channels get", method: "GET", path: "/v1/channels/" + escapedID,
			call: func(c *Client) (map[string]any, error) { return c.Channels.Get(ctx, id) },
		},
		{
			name: "channels update", method: "PATCH", path: "/v1/channels/" + escapedID, body: `{"enabled":true}`,
			call: func(c *Client) (map[string]any, error) {
				return c.Channels.Update(ctx, id, map[string]any{"enabled": true})
			},
		},
		{
			name: "channels list", method: "GET", path: "/v1/channels", query: "agent_id=agent+%2Fone&enabled=true&limit=2",
			call: func(c *Client) (map[string]any, error) {
				return c.Channels.List(ctx, url.Values{
					"agent_id": {"agent /one"}, "enabled": {"true"}, "limit": {"2"}, "tenantId": {"bad"},
				})
			},
		},
		{
			name: "channels test", method: "POST", path: "/v1/channels/" + escapedID + "/test", body: `{}`,
			call: func(c *Client) (map[string]any, error) {
				return c.Channels.Test(ctx, id, map[string]any{})
			},
		},
		{
			name: "channels statuses", method: "GET", path: "/v1/channels/statuses",
			call: func(c *Client) (map[string]any, error) { return c.Channels.ListStatuses(ctx) },
		},
		{
			name: "channels sessions", method: "GET", path: "/v1/channels/" + escapedID + "/sessions", query: "limit=2&offset=1",
			call: func(c *Client) (map[string]any, error) {
				return c.Channels.ListSessions(ctx, id, url.Values{"limit": {"2"}, "offset": {"1"}})
			},
		},
		{
			name: "channels platform channels", method: "GET", path: "/v1/channels/" + escapedID + "/platform-channels",
			call: func(c *Client) (map[string]any, error) { return c.Channels.ListPlatformChannels(ctx, id) },
		},
		{
			name: "issues list", method: "GET", path: "/v1/issues", query: "limit=2&query=boom+now&status_filter=1",
			call: func(c *Client) (map[string]any, error) {
				return c.Issues.List(ctx, url.Values{"limit": {"2"}, "query": {"boom now"}, "status_filter": {"1"}})
			},
		},
		{
			name: "issues get", method: "GET", path: "/v1/issues/" + escapedID,
			call: func(c *Client) (map[string]any, error) { return c.Issues.Get(ctx, id) },
		},
		{
			name: "issues get with trend window", method: "GET", path: "/v1/issues/" + escapedID, query: "from=2026-11-01T00%3A00%3A00Z&interval=1h",
			call: func(c *Client) (map[string]any, error) {
				return c.Issues.Get(ctx, id, url.Values{"from": {"2026-11-01T00:00:00Z"}, "interval": {"1h"}, "tenant_id": {"drop"}})
			},
		},
		{
			name: "issues update status", method: "POST", path: "/v1/issues/" + escapedID + "/status", body: `{"assignee":"dev","status":2}`,
			call: func(c *Client) (map[string]any, error) {
				return c.Issues.UpdateStatus(ctx, id, map[string]any{"status": 2, "assignee": "dev"})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
				assertTier3Request(t, r, tc.method, tc.path, tc.query, tc.body)
				fmt.Fprint(w, `{"returned":"yes"}`)
			})
			result, err := tc.call(client)
			if err != nil || result["returned"] != "yes" {
				t.Fatalf("result = %#v, error = %v", result, err)
			}
		})
	}

	t.Run("channels delete", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertTier3Request(t, r, "DELETE", "/v1/channels/"+escapedID, "", "")
			fmt.Fprint(w, `{}`)
		})
		if err := client.Channels.Delete(ctx, id); err != nil {
			t.Fatal(err)
		}
	})
}

func TestTier3SandboxFilesystemRoutes(t *testing.T) {
	ctx := context.Background()
	sandboxID := "sandbox /one"
	escapedSandboxID := "sandbox%20%2Fone"
	basePath := "/v1/sandbox/instances/" + escapedSandboxID + "/fs"

	t.Run("list", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertTier3Request(t, r, "GET", basePath+"/list", "path=%2Ftmp%2Fa+b", "")
			fmt.Fprint(w, `{"returned":"yes"}`)
		})
		result, err := client.Agents.Sandboxes.FS.List(ctx, sandboxID, url.Values{"path": {"/tmp/a b"}, "tenant_id": {"bad"}})
		if err != nil || result["returned"] != "yes" {
			t.Fatalf("result = %#v, error = %v", result, err)
		}
	})

	t.Run("upload", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertTier3Request(t, r, "POST", basePath+"/upload", "path=%2Ftmp%2Fa+b.txt", "hello")
			if got := r.Header.Get("Content-Type"); got != "application/octet-stream" {
				t.Fatalf("Content-Type = %q", got)
			}
			fmt.Fprint(w, `{"returned":"yes"}`)
		})
		result, err := client.Agents.Sandboxes.FS.Upload(ctx, sandboxID, "/tmp/a b.txt", []byte("hello"))
		if err != nil || result["returned"] != "yes" {
			t.Fatalf("result = %#v, error = %v", result, err)
		}
	})

	t.Run("download", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertTier3Request(t, r, "GET", basePath+"/download", "path=%2Ftmp%2Fa+b.bin", "")
			w.Header().Set("Content-Type", "application/octet-stream")
			fmt.Fprint(w, "downloaded")
		})
		result, err := client.Agents.Sandboxes.FS.Download(ctx, sandboxID, "/tmp/a b.bin")
		if err != nil || string(result) != "downloaded" {
			t.Fatalf("result = %q, error = %v", result, err)
		}
	})

	t.Run("download returns api errors", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertTier3Request(t, r, "GET", basePath+"/download", "path=%2Fmissing", "")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"code":5,"message":"missing"}`)
		})
		_, err := client.Agents.Sandboxes.FS.Download(ctx, sandboxID, "/missing")
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound || apiErr.Code != "5" {
			t.Fatalf("error = %T %v", err, err)
		}
	})

	type routeCase struct {
		name string
		path string
		body string
		call func(*Client) (map[string]any, error)
	}
	cases := []routeCase{
		{
			name: "mkdir", path: "/mkdir", body: `{"mode":"0755","path":"/tmp/a b"}`,
			call: func(c *Client) (map[string]any, error) {
				return c.Agents.Sandboxes.FS.Mkdir(ctx, sandboxID, map[string]any{"path": "/tmp/a b", "mode": "0755"})
			},
		},
		{
			name: "move", path: "/move", body: `{"destination":"/tmp/b","source":"/tmp/a"}`,
			call: func(c *Client) (map[string]any, error) {
				return c.Agents.Sandboxes.FS.Move(ctx, sandboxID, map[string]any{"source": "/tmp/a", "destination": "/tmp/b"})
			},
		},
		{
			name: "set permissions", path: "/permissions", body: `{"group":"staff","mode":"0640","owner":"runner","path":"/tmp/a"}`,
			call: func(c *Client) (map[string]any, error) {
				return c.Agents.Sandboxes.FS.SetPermissions(ctx, sandboxID, map[string]any{
					"path": "/tmp/a", "mode": "0640", "owner": "runner", "group": "staff",
				})
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
				assertTier3Request(t, r, "POST", basePath+tc.path, "", tc.body)
				fmt.Fprint(w, `{"returned":"yes"}`)
			})
			result, err := tc.call(client)
			if err != nil || result["returned"] != "yes" {
				t.Fatalf("result = %#v, error = %v", result, err)
			}
		})
	}

	t.Run("delete", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertTier3Request(t, r, "POST", basePath+"/delete", "", `{"path":"/tmp/a","recursive":true}`)
			fmt.Fprint(w, `{}`)
		})
		if err := client.Agents.Sandboxes.FS.Delete(ctx, sandboxID, map[string]any{"path": "/tmp/a", "recursive": true}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestTier3SandboxProcessRoutes(t *testing.T) {
	ctx := context.Background()
	sandboxID := "sandbox /one"
	sessionID := "session /one"
	commandID := "command /one"
	basePath := "/v1/sandbox/instances/sandbox%20%2Fone/process/sessions"

	type routeCase struct {
		name   string
		method string
		path   string
		body   string
		call   func(*Client) (map[string]any, error)
	}
	cases := []routeCase{
		{
			name: "create session", method: "POST", path: basePath, body: `{"session_id":"shell /one"}`,
			call: func(c *Client) (map[string]any, error) {
				return c.Agents.Sandboxes.Process.CreateSession(ctx, sandboxID, map[string]any{"session_id": "shell /one"})
			},
		},
		{
			name: "list sessions", method: "GET", path: basePath,
			call: func(c *Client) (map[string]any, error) {
				return c.Agents.Sandboxes.Process.ListSessions(ctx, sandboxID)
			},
		},
		{
			name: "execute session command", method: "POST", path: basePath + "/session%20%2Fone/exec", body: `{"command":"pwd","cwd":"/tmp","env":{"A":"B"},"run_async":true,"timeout_seconds":5}`,
			call: func(c *Client) (map[string]any, error) {
				return c.Agents.Sandboxes.Process.ExecuteSessionCommand(ctx, sandboxID, sessionID, map[string]any{
					"command": "pwd", "run_async": true, "timeout_seconds": 5, "env": map[string]string{"A": "B"}, "cwd": "/tmp",
				})
			},
		},
		{
			name: "get command status", method: "GET", path: basePath + "/session%20%2Fone/commands/command%20%2Fone",
			call: func(c *Client) (map[string]any, error) {
				return c.Agents.Sandboxes.Process.GetCommandStatus(ctx, sandboxID, sessionID, commandID)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
				assertTier3Request(t, r, tc.method, tc.path, "", tc.body)
				fmt.Fprint(w, `{"returned":"yes"}`)
			})
			result, err := tc.call(client)
			if err != nil || result["returned"] != "yes" {
				t.Fatalf("result = %#v, error = %v", result, err)
			}
		})
	}

	t.Run("delete session", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertTier3Request(t, r, "DELETE", basePath+"/session%20%2Fone", "", "")
			fmt.Fprint(w, `{}`)
		})
		if err := client.Agents.Sandboxes.Process.DeleteSession(ctx, sandboxID, sessionID); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("get command logs", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertTier3Request(t, r, "GET", basePath+"/session%20%2Fone/commands/command%20%2Fone/logs", "", "")
			fmt.Fprint(w, "line one\nline two\n")
		})
		result, err := client.Agents.Sandboxes.Process.GetCommandLogs(ctx, sandboxID, sessionID, commandID)
		if err != nil || result != "line one\nline two\n" {
			t.Fatalf("result = %q, error = %v", result, err)
		}
	})
}

func assertTier3Request(t *testing.T, request *http.Request, method, escapedPath, rawQuery, body string) {
	t.Helper()
	if request.Method != method || request.URL.EscapedPath() != escapedPath || request.URL.RawQuery != rawQuery {
		t.Fatalf(
			"request = %s %s?%s, want %s %s?%s",
			request.Method,
			request.URL.EscapedPath(),
			request.URL.RawQuery,
			method,
			escapedPath,
			rawQuery,
		)
	}
	var data []byte
	if request.Body != nil {
		var err error
		data, err = io.ReadAll(request.Body)
		if err != nil {
			t.Fatal(err)
		}
	}
	if string(data) != body {
		t.Fatalf("body = %q, want %q", data, body)
	}
}
