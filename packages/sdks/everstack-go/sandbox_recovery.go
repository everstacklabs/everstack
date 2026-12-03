package everstack

import (
	"context"
	"errors"
	"net/url"
	"time"
)

// SandboxRecoveryOperation reports durable capture or fresh-child provisioning.
type SandboxRecoveryOperation struct {
	OperationID  string `json:"operation_id"`
	Kind         string `json:"kind"`
	State        string `json:"state"`
	SandboxID    string `json:"sandbox_id"`
	CheckpointID string `json:"checkpoint_id"`
	ErrorCode    string `json:"error_code"`
}

func (r *AgentSandboxesResource) Fork(ctx context.Context, id, key, name string) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "POST", "/v1/sandbox/"+url.PathEscape(id)+"/fork", map[string]any{"idempotency_key": key, "name": name, "mode": "filesystem"}, nil, &out)
	return out, err
}
func (r *AgentSandboxesResource) CaptureCheckpoint(ctx context.Context, id, key string, retention time.Duration) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "POST", "/v1/sandbox/"+url.PathEscape(id)+"/checkpoints", map[string]any{"idempotency_key": key, "retention_seconds": int64(retention / time.Second)}, nil, &out)
	return out, err
}
func (r *AgentSandboxesResource) GetRecoveryOperation(ctx context.Context, id string) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "GET", "/v1/sandbox-recovery/operations/"+url.PathEscape(id), nil, nil, &out)
	return out, err
}
func (r *AgentSandboxesResource) ListCheckpoints(ctx context.Context, sandboxID string) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "GET", "/v1/sandbox-recovery/checkpoints", nil, url.Values{"sandbox_id": {sandboxID}}, &out)
	return out, err
}
func (r *AgentSandboxesResource) DeleteCheckpoint(ctx context.Context, id string) error {
	return r.t.Request(ctx, "DELETE", "/v1/sandbox-recovery/checkpoints/"+url.PathEscape(id), nil, nil, nil)
}
func (r *AgentSandboxesResource) RestoreCheckpoint(ctx context.Context, id, key, name string) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "POST", "/v1/sandbox-recovery/checkpoints/"+url.PathEscape(id)+"/restore", map[string]any{"idempotency_key": key, "name": name}, nil, &out)
	return out, err
}
func (r *AgentSandboxesResource) GetBackupSettings(ctx context.Context, id string) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "GET", "/v1/sandbox/"+url.PathEscape(id)+"/backup-settings", nil, nil, &out)
	return out, err
}
func (r *AgentSandboxesResource) UpdateBackupPolicy(ctx context.Context, id string, policy map[string]any) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "PUT", "/v1/sandbox/"+url.PathEscape(id)+"/backup-policy", map[string]any{"policy": policy}, nil, &out)
	return out, err
}
func (r *AgentSandboxesResource) EstimateRecoveryCost(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "GET", "/v1/sandbox-recovery/estimate", nil, nil, &out)
	return out, err
}

// WithCheckpoint invokes action only after the operation has a durable point.
// Keep the same key when retrying capture; action needs its own idempotency if
// the caller retries the entire protected workflow after action has begun.
func (r *AgentSandboxesResource) WithCheckpoint(ctx context.Context, id, key string, action func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	op, err := r.CaptureCheckpoint(ctx, id, key, 0)
	if err != nil {
		return err
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	field := func(v map[string]any, snake, camel string) string {
		if s, ok := v[snake].(string); ok {
			return s
		}
		s, _ := v[camel].(string)
		return s
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch op["state"] {
		case "completed":
			if field(op, "checkpoint_id", "checkpointId") == "" {
				return errors.New("completed operation has no checkpoint")
			}
			return action(ctx)
		case "failed", "error", "terminated":
			return errors.New("checkpoint protection failed")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		op, err = r.GetRecoveryOperation(ctx, field(op, "operation_id", "operationId"))
		if err != nil {
			return err
		}
	}
}

// WithBackupPolicy returns the observed protection outcome even when optional
// protection fails. Action errors propagate and the action is invoked once.
func (r *AgentSandboxesResource) WithBackupPolicy(ctx context.Context, id, key string, action func(context.Context) error) (string, error) {
	settings, err := r.GetBackupSettings(ctx, id)
	if err != nil {
		return "failed", err
	}
	policy, _ := settings["policy"].(map[string]any)
	enabled, _ := policy["enabled"].(bool)
	before, _ := policy["before_risky_action"].(bool)
	if !before {
		before, _ = policy["beforeRiskyAction"].(bool)
	}
	required, _ := policy["required"].(bool)
	state := "skipped"
	if enabled && before {
		err = r.WithCheckpoint(ctx, id, key, func(context.Context) error { return nil })
		if err != nil {
			if required || ctx.Err() != nil {
				return "failed", err
			}
			state = "failed"
		} else {
			state = "durable"
		}
	}
	if err := ctx.Err(); err != nil {
		return state, err
	}
	return state, action(ctx)
}
