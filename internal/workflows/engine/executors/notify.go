package executors

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
		webhookURL := interpolateVariables(node.GetConfigString("webhookUrl"), ec)
		if webhookURL == "" {
			return engine.NodeResult{Error: fmt.Errorf("webhook notify target requires webhookUrl")}
		}
		destination, err := webhookHost(webhookURL)
		if err != nil {
			return engine.NodeResult{Error: err}
		}
		body, err := json.Marshal(map[string]string{"text": message})
		if err != nil {
			return engine.NodeResult{Error: fmt.Errorf("encode webhook notification: %w", err)}
		}
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, webhookURL, bytes.NewReader(body))
		if err != nil {
			return engine.NodeResult{Error: fmt.Errorf("create webhook notification for %s: invalid request", destination)}
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := httpNodeClient.Do(req)
		if err != nil {
			return engine.NodeResult{Error: fmt.Errorf("send webhook notification to %s: request failed", destination)}
		}
		defer resp.Body.Close()
		responseBody, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPNodeResponseBytes+1))
		if err != nil {
			return engine.NodeResult{Error: fmt.Errorf("read webhook notification response from %s: response read failed", destination)}
		}
		if len(responseBody) > maxHTTPNodeResponseBytes {
			return engine.NodeResult{Error: fmt.Errorf("webhook notification response from %s exceeds %d MiB", destination, maxHTTPNodeResponseBytes>>20)}
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return engine.NodeResult{Error: fmt.Errorf("webhook notification to %s returned status %d", destination, resp.StatusCode)}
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

func webhookHost(rawURL string) (string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		return "", fmt.Errorf("webhook notification URL is invalid")
	}
	return parsed.Host, nil
}
