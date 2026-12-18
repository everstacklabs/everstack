package v1

import (
	"context"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/services/eval_runner"
)

func generateChatCompletionContent(ctx context.Context, tenantID string, payload map[string]interface{}) (string, error) {
	return eval_runner.GenerateText(ctx, tenantID, payload, 60*time.Second)
}

func stripJSONCodeFence(content string) string {
	content = strings.TrimSpace(content)
	if strings.HasPrefix(content, "```") {
		content = strings.TrimPrefix(content, "```json")
		content = strings.TrimPrefix(content, "```JSON")
		content = strings.TrimPrefix(content, "```")
		content = strings.TrimSpace(content)
		content = strings.TrimSuffix(content, "```")
	}
	return strings.TrimSpace(content)
}
