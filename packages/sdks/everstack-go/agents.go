package everstack

import (
	"context"
	"fmt"
	"net/url"
	"time"
)

// AgentsResource provides agent operations.
type AgentsResource struct {
	Sessions    *AgentSessionsResource
	Reviews     *AgentReviewsResource
	Sandboxes   *AgentSandboxesResource
	Lifecycle   *AgentLifecycleResource
	Memories    *AgentMemoriesResource
	Deployments *AgentDeploymentsResource
	Triggers    *AgentTriggersResource
	Links       *AgentLinksResource
	Channels    *AgentChannelsResource
	Crons       *AgentCronsResource
	Webhooks    *AgentWebhooksResource
	GitHub      *AgentGitHubResource
	SSHKeys     *AgentSSHKeysResource
	t           *Transport
}

func newAgentsResource(t *Transport) *AgentsResource {
	return &AgentsResource{
		Sessions:    &AgentSessionsResource{t: t},
		Reviews:     &AgentReviewsResource{t: t},
		Sandboxes:   newAgentSandboxesResource(t),
		Lifecycle:   &AgentLifecycleResource{t: t},
		Memories:    &AgentMemoriesResource{t: t},
		Deployments: &AgentDeploymentsResource{t: t},
		Triggers:    &AgentTriggersResource{t: t},
		Links:       &AgentLinksResource{t: t},
		Channels:    &AgentChannelsResource{t: t},
		Crons:       &AgentCronsResource{t: t},
		Webhooks:    &AgentWebhooksResource{t: t},
		GitHub:      &AgentGitHubResource{t: t},
		SSHKeys:     &AgentSSHKeysResource{t: t},
		t:           t,
	}
}

// Create creates an agent.
func (r *AgentsResource) Create(ctx context.Context, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", "/v1/agents", body, nil, &resp)
}

// Get retrieves an agent by ID.
func (r *AgentsResource) Get(ctx context.Context, agentID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/agents/%s", agentID), nil, nil, &resp)
}

// List lists agents.
func (r *AgentsResource) List(ctx context.Context, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/agents", nil, q, &resp)
}

// Update updates an agent.
func (r *AgentsResource) Update(ctx context.Context, agentID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "PATCH", fmt.Sprintf("/v1/agents/%s", agentID), body, nil, &resp)
}

// Delete deletes an agent.
func (r *AgentsResource) Delete(ctx context.Context, agentID string) error {
	return r.t.Request(ctx, "DELETE", fmt.Sprintf("/v1/agents/%s", agentID), nil, nil, nil)
}

// ImportFromOpencode imports an agent from Opencode format.
func (r *AgentsResource) ImportFromOpencode(ctx context.Context, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", "/v1/agents/import/opencode", body, nil, &resp)
}

// ExportToOpencode exports an agent to Opencode format.
func (r *AgentsResource) ExportToOpencode(ctx context.Context, agentID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/agents/%s/export/opencode", url.PathEscape(agentID)), nil, nil, &resp)
}

// --- Sessions ---

// AgentSessionsResource provides agent session operations.
type AgentSessionsResource struct {
	t *Transport
}

// Create creates a new agent session.
func (r *AgentSessionsResource) Create(ctx context.Context, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", "/v1/agents/sessions", body, nil, &resp)
}

// Get retrieves a session by ID.
func (r *AgentSessionsResource) Get(ctx context.Context, sessionID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/agents/sessions/%s", sessionID), nil, nil, &resp)
}

// List lists sessions.
func (r *AgentSessionsResource) List(ctx context.Context, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/agents/sessions", nil, q, &resp)
}

// RunTurn runs a single turn in a session.
func (r *AgentSessionsResource) RunTurn(ctx context.Context, sessionID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/agents/sessions/%s/turns", sessionID), body, nil, &resp)
}

// RunTurnStream runs a streaming turn in a session.
func (r *AgentSessionsResource) RunTurnStream(ctx context.Context, sessionID string, body map[string]any) (*Stream[map[string]any], error) {
	return newStream[map[string]any](ctx, r.t, "POST", fmt.Sprintf("/v1/agents/sessions/%s/turns/stream", sessionID), body)
}

// Cancel cancels an active session.
func (r *AgentSessionsResource) Cancel(ctx context.Context, sessionID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/agents/sessions/%s/cancel", sessionID), map[string]any{}, nil, &resp)
}

// Complete marks a session as complete.
func (r *AgentSessionsResource) Complete(ctx context.Context, sessionID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/agents/sessions/%s/complete", sessionID), map[string]any{}, nil, &resp)
}

// Steer injects a message into a running session.
func (r *AgentSessionsResource) Steer(ctx context.Context, sessionID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/agents/sessions/%s/steer", sessionID), body, nil, &resp)
}

// --- Reviews ---

// AgentReviewsResource provides HITL review operations.
type AgentReviewsResource struct {
	t *Transport
}

// Submit submits a review decision.
func (r *AgentReviewsResource) Submit(ctx context.Context, reviewID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/agents/reviews/%s/submit", reviewID), body, nil, &resp)
}

// Get retrieves a review by ID.
func (r *AgentReviewsResource) Get(ctx context.Context, reviewID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/agents/reviews/%s", reviewID), nil, nil, &resp)
}

// List lists reviews.
func (r *AgentReviewsResource) List(ctx context.Context, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/agents/reviews", nil, q, &resp)
}

// --- Sandboxes ---

// AgentSandboxesResource provides sandbox operations.
type AgentSandboxesResource struct {
	FS      *SandboxFSResource
	Process *SandboxProcessResource
	t       *Transport
}

func newAgentSandboxesResource(t *Transport) *AgentSandboxesResource {
	return &AgentSandboxesResource{
		FS:      &SandboxFSResource{t: t},
		Process: &SandboxProcessResource{t: t},
		t:       t,
	}
}

// Create creates a sandbox.
func (r *AgentSandboxesResource) Create(ctx context.Context, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", "/v1/sandbox", body, nil, &resp)
}

// GetOverview returns the sandbox overview.
func (r *AgentSandboxesResource) GetOverview(ctx context.Context) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/sandbox/overview", nil, nil, &resp)
}

// ListInstances lists sandbox instances.
func (r *AgentSandboxesResource) ListInstances(ctx context.Context, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/sandbox/instances", nil, q, &resp)
}

// GetInstance retrieves a sandbox instance.
func (r *AgentSandboxesResource) GetInstance(ctx context.Context, sandboxID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/sandbox/instances/%s", sandboxID), nil, nil, &resp)
}

// Recreate recreates a sandbox from an expired instance's configuration.
func (r *AgentSandboxesResource) Recreate(ctx context.Context, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", "/v1/sandbox/recreate", body, nil, &resp)
}

// GetStats retrieves sandbox statistics for a session.
func (r *AgentSandboxesResource) GetStats(ctx context.Context, sessionID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/sandbox/%s/stats", url.PathEscape(sessionID)), nil, nil, &resp)
}

// ListExecutions lists executions for a sandbox.
func (r *AgentSandboxesResource) ListExecutions(ctx context.Context, sandboxID string, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/sandbox/%s/executions", url.PathEscape(sandboxID)), nil, q, &resp)
}

// ListEvents lists lifecycle events for a sandbox.
func (r *AgentSandboxesResource) ListEvents(ctx context.Context, sandboxID string, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/sandbox/%s/events", url.PathEscape(sandboxID)), nil, q, &resp)
}

// ListTemplates lists sandbox templates.
func (r *AgentSandboxesResource) ListTemplates(ctx context.Context, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/sandbox/templates", nil, q, &resp)
}

// GetTemplate retrieves a sandbox template by ID or slug.
func (r *AgentSandboxesResource) GetTemplate(ctx context.Context, templateID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/sandbox/templates/%s", url.PathEscape(templateID)), nil, nil, &resp)
}

// ExposePort exposes a port for a sandbox session.
func (r *AgentSandboxesResource) ExposePort(ctx context.Context, sessionID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/sandbox/%s/ports", url.PathEscape(sessionID)), body, nil, &resp)
}

// UnexposePort removes an exposed sandbox port.
func (r *AgentSandboxesResource) UnexposePort(ctx context.Context, sessionID string, port int) error {
	return r.t.Request(ctx, "DELETE", fmt.Sprintf("/v1/sandbox/%s/ports/%d", url.PathEscape(sessionID), port), nil, nil, nil)
}

// ListExposedPorts lists exposed ports for a sandbox session.
func (r *AgentSandboxesResource) ListExposedPorts(ctx context.Context, sessionID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/sandbox/%s/ports", url.PathEscape(sessionID)), nil, nil, &resp)
}

// DetectListeningPorts detects listening ports for a sandbox session.
func (r *AgentSandboxesResource) DetectListeningPorts(ctx context.Context, sessionID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/sandbox/%s/ports/detect", url.PathEscape(sessionID)), nil, nil, &resp)
}

// GetSpawnTree retrieves all nodes in a spawn tree.
func (r *AgentSandboxesResource) GetSpawnTree(ctx context.Context, treeID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/agents/spawn-trees/%s", url.PathEscape(treeID)), nil, nil, &resp)
}

// ListSpawnNodes lists spawn nodes for a session.
func (r *AgentSandboxesResource) ListSpawnNodes(ctx context.Context, sessionID string, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/agents/sessions/%s/spawn-nodes", url.PathEscape(sessionID)), nil, q, &resp)
}

// UpdateAutoIntervals updates sandbox auto-lifecycle intervals.
func (r *AgentSandboxesResource) UpdateAutoIntervals(ctx context.Context, sandboxID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/sandbox/instances/%s/auto-intervals", url.PathEscape(sandboxID)), body, nil, &resp)
}

// Start starts a stopped or archived sandbox.
func (r *AgentSandboxesResource) Start(ctx context.Context, sandboxID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/sandbox/instances/%s/start", url.PathEscape(sandboxID)), nil, nil, &resp)
}

// Archive archives a stopped sandbox.
func (r *AgentSandboxesResource) Archive(ctx context.Context, sandboxID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/sandbox/instances/%s/archive", url.PathEscape(sandboxID)), nil, nil, &resp)
}

// Delete permanently deletes a sandbox instance.
func (r *AgentSandboxesResource) Delete(ctx context.Context, sandboxID string) error {
	return r.t.Request(ctx, "DELETE", fmt.Sprintf("/v1/sandbox/instances/%s", url.PathEscape(sandboxID)), nil, nil, nil)
}

// Recover recovers a sandbox from an error state.
func (r *AgentSandboxesResource) Recover(ctx context.Context, sandboxID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/sandbox/instances/%s/recover", url.PathEscape(sandboxID)), nil, nil, &resp)
}

// Destroy destroys a sandbox.
func (r *AgentSandboxesResource) Destroy(ctx context.Context, sessionID string) error {
	return r.t.Request(ctx, "DELETE", fmt.Sprintf("/v1/sandbox/%s", sessionID), nil, nil, nil)
}

// Stop stops a sandbox.
func (r *AgentSandboxesResource) Stop(ctx context.Context, sandboxID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/sandbox/%s/stop", sandboxID), map[string]any{}, nil, &resp)
}

// Revive revives a stopped sandbox.
func (r *AgentSandboxesResource) Revive(ctx context.Context, sandboxID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/sandbox/%s/revive", sandboxID), map[string]any{}, nil, &resp)
}

// Terminate permanently terminates a sandbox.
func (r *AgentSandboxesResource) Terminate(ctx context.Context, sandboxID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/sandbox/%s/terminate", sandboxID), map[string]any{}, nil, &resp)
}

// SandboxFSResource provides filesystem operations inside a sandbox.
type SandboxFSResource struct {
	t *Transport
}

// List lists files at a sandbox path.
func (r *SandboxFSResource) List(ctx context.Context, sandboxID string, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	path := fmt.Sprintf("/v1/sandbox/instances/%s/fs/list", url.PathEscape(sandboxID))
	return resp, r.t.Request(ctx, "GET", path, nil, q, &resp)
}

// Upload writes raw bytes to a sandbox path.
func (r *SandboxFSResource) Upload(ctx context.Context, sandboxID, path string, content []byte) (map[string]any, error) {
	requestPath := fmt.Sprintf("/v1/sandbox/instances/%s/fs/upload", url.PathEscape(sandboxID))
	data, status, err := r.t.requestBytes(
		ctx,
		"POST",
		requestPath,
		content,
		url.Values{"path": {path}},
		"application/octet-stream",
	)
	if err != nil {
		return nil, err
	}
	var resp map[string]any
	return resp, decodeResponse(data, status, &resp)
}

// Download reads raw bytes from a sandbox path.
func (r *SandboxFSResource) Download(ctx context.Context, sandboxID, path string) ([]byte, error) {
	requestPath := fmt.Sprintf("/v1/sandbox/instances/%s/fs/download", url.PathEscape(sandboxID))
	data, _, err := r.t.requestBytes(ctx, "GET", requestPath, nil, url.Values{"path": {path}}, "")
	return data, err
}

// Mkdir creates a directory inside a sandbox.
func (r *SandboxFSResource) Mkdir(ctx context.Context, sandboxID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	path := fmt.Sprintf("/v1/sandbox/instances/%s/fs/mkdir", url.PathEscape(sandboxID))
	return resp, r.t.Request(ctx, "POST", path, body, nil, &resp)
}

// Delete deletes a file or directory inside a sandbox.
func (r *SandboxFSResource) Delete(ctx context.Context, sandboxID string, body map[string]any) error {
	path := fmt.Sprintf("/v1/sandbox/instances/%s/fs/delete", url.PathEscape(sandboxID))
	return r.t.Request(ctx, "POST", path, body, nil, nil)
}

// Move moves a file or directory inside a sandbox.
func (r *SandboxFSResource) Move(ctx context.Context, sandboxID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	path := fmt.Sprintf("/v1/sandbox/instances/%s/fs/move", url.PathEscape(sandboxID))
	return resp, r.t.Request(ctx, "POST", path, body, nil, &resp)
}

// SetPermissions changes permissions or ownership inside a sandbox.
func (r *SandboxFSResource) SetPermissions(ctx context.Context, sandboxID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	path := fmt.Sprintf("/v1/sandbox/instances/%s/fs/permissions", url.PathEscape(sandboxID))
	return resp, r.t.Request(ctx, "POST", path, body, nil, &resp)
}

// SandboxProcessResource provides persistent process session operations.
type SandboxProcessResource struct {
	t *Transport
}

// CreateSession creates a persistent process session.
func (r *SandboxProcessResource) CreateSession(ctx context.Context, sandboxID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	path := fmt.Sprintf("/v1/sandbox/instances/%s/process/sessions", url.PathEscape(sandboxID))
	return resp, r.t.Request(ctx, "POST", path, body, nil, &resp)
}

// ListSessions lists persistent process sessions.
func (r *SandboxProcessResource) ListSessions(ctx context.Context, sandboxID string) (map[string]any, error) {
	var resp map[string]any
	path := fmt.Sprintf("/v1/sandbox/instances/%s/process/sessions", url.PathEscape(sandboxID))
	return resp, r.t.Request(ctx, "GET", path, nil, nil, &resp)
}

// DeleteSession deletes a persistent process session.
func (r *SandboxProcessResource) DeleteSession(ctx context.Context, sandboxID, sessionID string) error {
	path := fmt.Sprintf(
		"/v1/sandbox/instances/%s/process/sessions/%s",
		url.PathEscape(sandboxID),
		url.PathEscape(sessionID),
	)
	return r.t.Request(ctx, "DELETE", path, nil, nil, nil)
}

// ExecuteSessionCommand executes a command in a persistent process session.
func (r *SandboxProcessResource) ExecuteSessionCommand(
	ctx context.Context,
	sandboxID string,
	sessionID string,
	body map[string]any,
) (map[string]any, error) {
	var resp map[string]any
	path := fmt.Sprintf(
		"/v1/sandbox/instances/%s/process/sessions/%s/exec",
		url.PathEscape(sandboxID),
		url.PathEscape(sessionID),
	)
	if async, _ := body["run_async"].(bool); !async {
		// A synchronous exec answers only when the command ends, so the call
		// has to outlast the command's own timeout.
		ctx = withMinRequestTimeout(ctx, execRequestTimeout(body["timeout_seconds"]))
	}
	return resp, r.t.Request(ctx, "POST", path, body, nil, &resp)
}

// The gateway runs a synchronous exec for timeout_seconds (60 s when unset, at
// most an hour) and replies when it ends; the request needs that plus a margin.
const (
	execDefaultSeconds = 60
	execMaxSeconds     = 3600
	execGrace          = time.Minute
)

func execRequestTimeout(v any) time.Duration {
	seconds := 0.0
	switch n := v.(type) {
	case int:
		seconds = float64(n)
	case int32:
		seconds = float64(n)
	case int64:
		seconds = float64(n)
	case float32:
		seconds = float64(n)
	case float64:
		seconds = n
	}
	if seconds <= 0 {
		seconds = execDefaultSeconds
	}
	if seconds > execMaxSeconds {
		seconds = execMaxSeconds
	}
	return time.Duration(seconds*float64(time.Second)) + execGrace
}

// GetCommandStatus retrieves a process session command's status.
func (r *SandboxProcessResource) GetCommandStatus(
	ctx context.Context,
	sandboxID string,
	sessionID string,
	commandID string,
) (map[string]any, error) {
	var resp map[string]any
	path := fmt.Sprintf(
		"/v1/sandbox/instances/%s/process/sessions/%s/commands/%s",
		url.PathEscape(sandboxID),
		url.PathEscape(sessionID),
		url.PathEscape(commandID),
	)
	return resp, r.t.Request(ctx, "GET", path, nil, nil, &resp)
}

// GetCommandLogs returns a process session command's logs as text.
func (r *SandboxProcessResource) GetCommandLogs(
	ctx context.Context,
	sandboxID string,
	sessionID string,
	commandID string,
) (string, error) {
	path := fmt.Sprintf(
		"/v1/sandbox/instances/%s/process/sessions/%s/commands/%s/logs",
		url.PathEscape(sandboxID),
		url.PathEscape(sessionID),
		url.PathEscape(commandID),
	)
	data, _, err := r.t.requestBytes(ctx, "GET", path, nil, nil, "")
	return string(data), err
}

// --- Lifecycle ---

// AgentLifecycleResource provides persistent agent lifecycle operations.
type AgentLifecycleResource struct {
	t *Transport
}

// Provision provisions a persistent agent.
func (r *AgentLifecycleResource) Provision(ctx context.Context, agentID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/agents/%s/provision", agentID), body, nil, &resp)
}

// Sleep puts an agent to sleep.
func (r *AgentLifecycleResource) Sleep(ctx context.Context, agentID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/agents/%s/sleep", agentID), map[string]any{}, nil, &resp)
}

// Wake wakes a sleeping agent.
func (r *AgentLifecycleResource) Wake(ctx context.Context, agentID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/agents/%s/wake", agentID), map[string]any{}, nil, &resp)
}

// --- Memories ---

// AgentMemoriesResource provides agent memory operations.
type AgentMemoriesResource struct {
	t *Transport
}

// Setup configures the agent memory backend.
func (r *AgentMemoriesResource) Setup(ctx context.Context, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", "/v1/agents/memory/setup", body, nil, &resp)
}

// List lists memories for an agent.
func (r *AgentMemoriesResource) List(ctx context.Context, agentID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/agents/%s/memories", agentID), nil, nil, &resp)
}

// Create creates a memory for an agent.
func (r *AgentMemoriesResource) Create(ctx context.Context, agentID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/agents/%s/memories", agentID), body, nil, &resp)
}

// Update updates a memory.
func (r *AgentMemoriesResource) Update(ctx context.Context, memoryID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "PATCH", fmt.Sprintf("/v1/agents/memories/%s", memoryID), body, nil, &resp)
}

// Deactivate deactivates a memory.
func (r *AgentMemoriesResource) Deactivate(ctx context.Context, memoryID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/agents/memories/%s/deactivate", memoryID), map[string]any{}, nil, &resp)
}

// Delete deletes a memory.
func (r *AgentMemoriesResource) Delete(ctx context.Context, memoryID string) error {
	return r.t.Request(ctx, "DELETE", fmt.Sprintf("/v1/agents/memories/%s", memoryID), nil, nil, nil)
}

// --- Deployments ---

// AgentDeploymentsResource provides agent deployment operations.
type AgentDeploymentsResource struct {
	t *Transport
}

// Deploy deploys an agent.
func (r *AgentDeploymentsResource) Deploy(ctx context.Context, agentID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/agents/%s/deploy", agentID), body, nil, &resp)
}

// List lists deployments for an agent.
func (r *AgentDeploymentsResource) List(ctx context.Context, agentID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/agents/%s/deployments", agentID), nil, nil, &resp)
}

// Get retrieves a deployment by ID.
func (r *AgentDeploymentsResource) Get(ctx context.Context, deploymentID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/deployments/%s", deploymentID), nil, nil, &resp)
}

// Update updates a deployment.
func (r *AgentDeploymentsResource) Update(ctx context.Context, deploymentID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "PATCH", fmt.Sprintf("/v1/deployments/%s", deploymentID), body, nil, &resp)
}

// CreateKey creates an API key for a deployment.
func (r *AgentDeploymentsResource) CreateKey(ctx context.Context, deploymentID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/deployments/%s/keys", url.PathEscape(deploymentID)), body, nil, &resp)
}

// ListKeys lists API keys for a deployment.
func (r *AgentDeploymentsResource) ListKeys(ctx context.Context, deploymentID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/deployments/%s/keys", url.PathEscape(deploymentID)), nil, nil, &resp)
}

// RevokeKey revokes a deployment API key.
func (r *AgentDeploymentsResource) RevokeKey(ctx context.Context, keyID string) error {
	return r.t.Request(ctx, "DELETE", fmt.Sprintf("/v1/deployments/keys/%s", url.PathEscape(keyID)), nil, nil, nil)
}

// ListInvocations lists invocation history for a deployment.
func (r *AgentDeploymentsResource) ListInvocations(ctx context.Context, deploymentID string, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/deployments/%s/invocations", url.PathEscape(deploymentID)), nil, q, &resp)
}

// --- Triggers ---

// AgentTriggersResource provides agent trigger operations.
type AgentTriggersResource struct {
	t *Transport
}

// Create creates a trigger for an agent.
func (r *AgentTriggersResource) Create(ctx context.Context, agentID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/agents/%s/triggers", agentID), body, nil, &resp)
}

// List lists triggers for an agent.
func (r *AgentTriggersResource) List(ctx context.Context, agentID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/agents/%s/triggers", agentID), nil, nil, &resp)
}

// Get retrieves a trigger by ID.
func (r *AgentTriggersResource) Get(ctx context.Context, triggerID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/agent-triggers/%s", triggerID), nil, nil, &resp)
}

// Update updates a trigger.
func (r *AgentTriggersResource) Update(ctx context.Context, triggerID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "PATCH", fmt.Sprintf("/v1/agent-triggers/%s", triggerID), body, nil, &resp)
}

// Delete deletes a trigger.
func (r *AgentTriggersResource) Delete(ctx context.Context, triggerID string) error {
	return r.t.Request(ctx, "DELETE", fmt.Sprintf("/v1/agent-triggers/%s", triggerID), nil, nil, nil)
}

// Test fires a trigger with a synthetic payload.
func (r *AgentTriggersResource) Test(ctx context.Context, triggerID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/agent-triggers/%s/test", url.PathEscape(triggerID)), body, nil, &resp)
}

// ListExecutions lists execution history for a trigger.
func (r *AgentTriggersResource) ListExecutions(ctx context.Context, triggerID string, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/agent-triggers/%s/executions", url.PathEscape(triggerID)), nil, q, &resp)
}

// --- Crons ---

// AgentCronsResource provides sandbox cron operations.
type AgentCronsResource struct {
	t *Transport
}

// Create creates a sandbox cron schedule.
func (r *AgentCronsResource) Create(ctx context.Context, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", "/v1/sandbox/crons", body, nil, &resp)
}

// Update updates a sandbox cron schedule.
func (r *AgentCronsResource) Update(ctx context.Context, cronID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "PATCH", fmt.Sprintf("/v1/sandbox/crons/%s", url.PathEscape(cronID)), body, nil, &resp)
}

// Delete deletes a sandbox cron schedule.
func (r *AgentCronsResource) Delete(ctx context.Context, cronID string) error {
	return r.t.Request(ctx, "DELETE", fmt.Sprintf("/v1/sandbox/crons/%s", url.PathEscape(cronID)), nil, nil, nil)
}

// List lists sandbox cron schedules.
func (r *AgentCronsResource) List(ctx context.Context, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/sandbox/crons", nil, q, &resp)
}

// --- Webhooks ---

// AgentWebhooksResource provides sandbox webhook operations.
type AgentWebhooksResource struct {
	t *Transport
}

// Create creates a sandbox webhook.
func (r *AgentWebhooksResource) Create(ctx context.Context, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", "/v1/sandbox/webhooks", body, nil, &resp)
}

// Delete deletes a sandbox webhook.
func (r *AgentWebhooksResource) Delete(ctx context.Context, webhookID string) error {
	return r.t.Request(ctx, "DELETE", fmt.Sprintf("/v1/sandbox/webhooks/%s", url.PathEscape(webhookID)), nil, nil, nil)
}

// List lists sandbox webhooks.
func (r *AgentWebhooksResource) List(ctx context.Context, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/sandbox/webhooks", nil, q, &resp)
}

// ListTriggerHistory lists shared sandbox trigger execution history.
func (r *AgentWebhooksResource) ListTriggerHistory(ctx context.Context, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/sandbox/triggers", nil, q, &resp)
}

// --- GitHub ---

// AgentGitHubResource provides GitHub integration operations.
type AgentGitHubResource struct {
	t *Transport
}

// ListInstallations lists active GitHub App installations.
func (r *AgentGitHubResource) ListInstallations(ctx context.Context) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/integrations/github/installations", nil, nil, &resp)
}

// RemoveInstallation removes a GitHub App installation.
func (r *AgentGitHubResource) RemoveInstallation(ctx context.Context, installationID string) error {
	return r.t.Request(ctx, "DELETE", fmt.Sprintf("/v1/integrations/github/installations/%s", url.PathEscape(installationID)), nil, nil, nil)
}

// LinkInstallation links a pending GitHub App installation.
func (r *AgentGitHubResource) LinkInstallation(ctx context.Context, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", "/v1/integrations/github/installations/link", body, nil, &resp)
}

// ListRepositories lists repositories for a GitHub App installation.
func (r *AgentGitHubResource) ListRepositories(ctx context.Context, installationID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/integrations/github/installations/%s/repos", url.PathEscape(installationID)), nil, nil, &resp)
}

// ListBranches lists branches for a GitHub repository.
func (r *AgentGitHubResource) ListBranches(ctx context.Context, installationID, owner, repo string) (map[string]any, error) {
	var resp map[string]any
	path := fmt.Sprintf(
		"/v1/integrations/github/installations/%s/repos/%s/%s/branches",
		url.PathEscape(installationID),
		url.PathEscape(owner),
		url.PathEscape(repo),
	)
	return resp, r.t.Request(ctx, "GET", path, nil, nil, &resp)
}

// --- SSH keys ---

// AgentSSHKeysResource provides SSH key and sandbox access operations.
type AgentSSHKeysResource struct {
	t *Transport
}

// Add adds an SSH public key.
func (r *AgentSSHKeysResource) Add(ctx context.Context, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", "/v1/settings/ssh-keys", body, nil, &resp)
}

// List lists SSH public keys.
func (r *AgentSSHKeysResource) List(ctx context.Context) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/settings/ssh-keys", nil, nil, &resp)
}

// Delete deletes an SSH public key.
func (r *AgentSSHKeysResource) Delete(ctx context.Context, keyID string) error {
	return r.t.Request(ctx, "DELETE", fmt.Sprintf("/v1/settings/ssh-keys/%s", url.PathEscape(keyID)), nil, nil, nil)
}

// GrantSandboxAccess grants SSH access to a sandbox.
func (r *AgentSSHKeysResource) GrantSandboxAccess(ctx context.Context, sandboxID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/sandbox/%s/ssh/access", url.PathEscape(sandboxID)), body, nil, &resp)
}

// RevokeSandboxAccess revokes a user's SSH access to a sandbox.
func (r *AgentSSHKeysResource) RevokeSandboxAccess(ctx context.Context, sandboxID, userID string) error {
	return r.t.Request(
		ctx,
		"DELETE",
		fmt.Sprintf("/v1/sandbox/%s/ssh/access/%s", url.PathEscape(sandboxID), url.PathEscape(userID)),
		nil,
		nil,
		nil,
	)
}

// GetSandboxInfo retrieves SSH connection information for a sandbox.
func (r *AgentSSHKeysResource) GetSandboxInfo(ctx context.Context, sandboxID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/sandbox/%s/ssh/info", url.PathEscape(sandboxID)), nil, nil, &resp)
}

// --- Links ---

// AgentLinksResource provides agent link operations.
type AgentLinksResource struct {
	t *Transport
}

// Create creates a link between agents.
func (r *AgentLinksResource) Create(ctx context.Context, sourceAgentID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/agents/%s/links", sourceAgentID), body, nil, &resp)
}

// List lists links for an agent.
func (r *AgentLinksResource) List(ctx context.Context, agentID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/agents/%s/links", agentID), nil, nil, &resp)
}

// Delete deletes a link.
func (r *AgentLinksResource) Delete(ctx context.Context, linkID string) error {
	return r.t.Request(ctx, "DELETE", fmt.Sprintf("/v1/agent-links/%s", linkID), nil, nil, nil)
}

// --- Channels ---

// AgentChannelsResource provides channel binding operations.
type AgentChannelsResource struct {
	t *Transport
}

// Bind binds a channel to an agent.
func (r *AgentChannelsResource) Bind(ctx context.Context, agentID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/agents/%s/channels", agentID), body, nil, &resp)
}

// Unbind unbinds a channel from an agent.
func (r *AgentChannelsResource) Unbind(ctx context.Context, agentID, channelConfigID string) error {
	return r.t.Request(ctx, "DELETE", fmt.Sprintf("/v1/agents/%s/channels/%s", agentID, channelConfigID), nil, nil, nil)
}

// List lists channel bindings for an agent.
func (r *AgentChannelsResource) List(ctx context.Context, agentID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/agents/%s/channels", agentID), nil, nil, &resp)
}
