package everstack

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// normalizeFrame handles both OpenAI JSON and native gateway envelopes.
func normalizeFrame(data []byte, status int, unwrap bool) ([]byte, error) {
	var frame map[string]json.RawMessage
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		if err := json.Unmarshal(data, &frame); err != nil {
			return nil, err
		}
		// Only a frame that is nothing but an error is an error envelope. A
		// Responses object also has an "error" field, set when the turn
		// failed, and that object must reach the caller intact.
		if len(frame) == 1 && isJSONObject(frame["error"]) {
			return nil, parseAPIError(status, data)
		}
		if unwrap && len(frame) == 1 && isJSONObject(frame["result"]) {
			return frame["result"], nil
		}
	}
	return data, nil
}

func isJSONObject(data []byte) bool {
	return bytes.HasPrefix(bytes.TrimSpace(data), []byte("{"))
}

func decodeResponse(data []byte, status int, result any) error {
	data, err := normalizeFrame(data, status, true)
	if err != nil {
		return err
	}
	if result == nil {
		return nil
	}
	if err := json.Unmarshal(data, result); err != nil {
		return fmt.Errorf("everstack: decode response: %w", err)
	}
	return nil
}

func decodeResponseSnapshots(data []byte, status int, result any) error {
	data = bytes.TrimSpace(data)
	// A single plain object can be pretty-printed rather than line-delimited.
	if isJSONObject(data) && json.Valid(data) {
		if _, err := normalizeFrame(data, status, false); err != nil {
			return err
		}
		var frame map[string]json.RawMessage
		if err := json.Unmarshal(data, &frame); err != nil {
			return err
		}
		if snapshot, exists := frame["result"]; exists {
			if !isJSONObject(snapshot) {
				return &APIError{StatusCode: status, Message: "empty response stream"}
			}
			return decodeResponse(snapshot, status, result)
		}
		return decodeResponse(data, status, result)
	}
	var last json.RawMessage
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		_, err := normalizeFrame(line, status, false)
		if err != nil {
			return err
		}
		var frame map[string]json.RawMessage
		if err := json.Unmarshal(line, &frame); err != nil {
			return fmt.Errorf("everstack: decode response: %w", err)
		}
		if isJSONObject(frame["result"]) {
			last = frame["result"]
		}
	}
	if last == nil {
		return &APIError{StatusCode: status, Message: "empty response stream"}
	}
	return decodeResponse(last, status, result)
}
