package executors

import (
	"context"

	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

// WebhookExecutor handles webhook invocation nodes with retry logic.
type WebhookExecutor struct{}

func (e *WebhookExecutor) NodeType() string { return "webhook" }

func (e *WebhookExecutor) Execute(ctx context.Context, node *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	return executeRequest(ctx, node, ec, true)
}
