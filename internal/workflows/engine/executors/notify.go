package executors

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

type Notifier interface {
	Notify(ctx context.Context, tenantID, channelConfigID, channelRef, text string) error
}

type NotifyExecutor struct {
	Notifier Notifier
}

func (e *NotifyExecutor) NodeType() string { return "notify" }

func (e *NotifyExecutor) Execute(ctx context.Context, node *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	message := interpolateVariables(node.GetConfigString("message"), ec)
	if message == "" {
		return engine.NodeResult{Error: fmt.Errorf("notify node message is required")}
	}

	switch node.GetConfigString("target") {
	case "channel":
		if e.Notifier == nil {
			return engine.NodeResult{Error: fmt.Errorf("channel notifier is not configured")}
		}
		configID := node.GetConfigString("channelConfigId")
		channelRef := node.GetConfigString("channelRef")
		if configID == "" || channelRef == "" {
			return engine.NodeResult{Error: fmt.Errorf("channel notify target requires channelConfigId and channelRef")}
		}
		if err := e.Notifier.Notify(ctx, ec.TenantID, configID, channelRef, message); err != nil {
			return engine.NodeResult{Error: fmt.Errorf("send channel notification: %w", err)}
		}

	case "webhook":
		url := interpolateVariables(node.GetConfigString("webhookUrl"), ec)
		if url == "" {
			return engine.NodeResult{Error: fmt.Errorf("webhook notify target requires webhookUrl")}
		}
		body, err := json.Marshal(map[string]string{"text": message})
		if err != nil {
			return engine.NodeResult{Error: fmt.Errorf("encode webhook notification: %w", err)}
		}
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return engine.NodeResult{Error: fmt.Errorf("create webhook notification: %w", err)}
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := httpNodeClient.Do(req)
		if err != nil {
			return engine.NodeResult{Error: fmt.Errorf("send webhook notification: %w", err)}
		}
		defer resp.Body.Close()
		responseBody, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPNodeResponseBytes+1))
		if err != nil {
			return engine.NodeResult{Error: fmt.Errorf("read webhook notification response: %w", err)}
		}
		if len(responseBody) > maxHTTPNodeResponseBytes {
			return engine.NodeResult{Error: fmt.Errorf("webhook notification response exceeds %d MiB", maxHTTPNodeResponseBytes>>20)}
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return engine.NodeResult{Error: fmt.Errorf("webhook notification returned status %d", resp.StatusCode)}
		}
		ec.SetNodeData("status_code", fmt.Sprintf("%d", resp.StatusCode))

	default:
		return engine.NodeResult{Error: fmt.Errorf("notify target must be channel or webhook")}
	}

	return engine.NodeResult{NextHandle: "out", Output: map[string]interface{}{
		"delivered": true,
		"target":    node.GetConfigString("target"),
	}}
}
