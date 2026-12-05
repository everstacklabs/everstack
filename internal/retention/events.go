package retention

import "context"

// EventMetadata projects inference events before either event persistence or
// projection publication. Never add free-form errors, request headers,
// metadata, inputs, outputs, tool arguments or URLs to this allowlist.
func EventMetadata(ctx context.Context, payload map[string]any) map[string]any {
	if !Enabled(ctx) {
		return payload
	}
	result := make(map[string]any)
	for _, key := range []string{
		"session_id", "request_id", "user_id", "api_key", "api_key_hash",
		"model", "provider", "requested_model", "actual_model", "correlation_id",
		"started_at", "timestamp", "completed_at", "error_type",
	} {
		if value, ok := payload[key].(string); ok {
			result[key] = value
		}
	}
	for _, key := range []string{
		"stream", "message_count", "input_count", "dimensions", "temperature",
		"max_tokens", "duration_ms", "tokens_used", "success", "fallback_attempts",
	} {
		switch value := payload[key].(type) {
		case int, int32, int64, uint, uint32, uint64, float32, float64, bool, *int, *float64:
			result[key] = value
		}
	}
	result["zero_data_retention"] = true
	return result
}
