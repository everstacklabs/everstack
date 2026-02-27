package eval_runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// ScoreConfig holds the config needed to run an LLM judge or code scorer.
type ScoreConfig struct {
	ID             string   `db:"id"`
	Name           string   `db:"name"`
	DataType       string   `db:"data_type"`
	EvalPrompt     string   `db:"eval_prompt"`
	EvalModel      string   `db:"eval_model"`
	MinValue       *float64 `db:"min_value"`
	MaxValue       *float64 `db:"max_value"`
	ScorerCode     string   `db:"scorer_code"`
	ScorerLanguage string   `db:"scorer_language"`
	UseSandbox     bool     `db:"use_sandbox"`
}

// ScoreResult holds the result of a single scorer invocation.
type ScoreResult struct {
	Name   string
	Value  interface{} // float64 for numeric, bool for boolean, string for categorical
	Reason string
	Error  string
}

// modelCache caches the resolved model per tenant for the duration of a run.
type modelCache struct {
	mu    sync.Mutex
	cache map[string]string // tenantID -> model
}

var evalModelCache = &modelCache{cache: make(map[string]string)}

func (mc *modelCache) get(tenantID string) (string, bool) {
	mc.mu.Lock()
	defer mc.mu.Unlock()
	m, ok := mc.cache[tenantID]
	return m, ok
}

func (mc *modelCache) set(tenantID, model string) {
	mc.mu.Lock()
	defer mc.mu.Unlock()
	mc.cache[tenantID] = model
}

// loadScoreConfigs queries the DB for the given config IDs.
func (r *Runner) loadScoreConfigs(ctx context.Context, tenantID string, configIDs []string) ([]ScoreConfig, error) {
	if len(configIDs) == 0 {
		return nil, nil
	}

	var configs []ScoreConfig
	query := `
		SELECT id, name, data_type, eval_prompt, eval_model, min_value, max_value,
			scorer_code, scorer_language, use_sandbox
		FROM score_configs
		WHERE tenant_id = $1 AND id = ANY($2) AND is_archived = false
	`
	if err := r.db.SelectContext(ctx, &configs, query, tenantID, configIDs); err != nil {
		return nil, fmt.Errorf("failed to load score configs: %w", err)
	}
	return configs, nil
}

// runScorer executes a single LLM judge scorer against an item.
func (r *Runner) runScorer(ctx context.Context, tenantID string, cfg ScoreConfig, input, output, expectedOutput interface{}, retrievedContext string) (*ScoreResult, error) {
	model, err := r.resolveEvalModel(ctx, tenantID, cfg.EvalModel)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve eval model: %w", err)
	}

	userPrompt := buildJudgePrompt(cfg.EvalPrompt, input, output, expectedOutput, retrievedContext)

	systemPrompt := `You are an expert evaluation judge. Analyze the provided data and return a JSON object with exactly two fields:
- "score": a numeric value representing your assessment
- "reason": a brief explanation of your score

Return ONLY valid JSON. Do not include any other text or markdown formatting.`

	reqPayload := map[string]interface{}{
		"model": model,
		"messages": []map[string]interface{}{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
		"stream": false,
		"response_format": map[string]interface{}{
			"type": "json_object",
		},
	}

	body, _ := json.Marshal(reqPayload)
	url := evalRunnerGatewayURL()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to build judge request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if key := os.Getenv("MF_EVAL_RUNNER_API_KEY"); key != "" {
		httpReq.Header.Set("x-mf-api-key", key)
	} else {
		httpReq.Header.Set("Sec-Fetch-Site", "same-origin")
	}

	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("judge request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("judge request failed (%d): %s", resp.StatusCode, string(respBody))
	}

	var respMap map[string]interface{}
	if err := json.Unmarshal(respBody, &respMap); err != nil {
		return nil, fmt.Errorf("failed to parse judge response: %w", err)
	}

	content := extractJudgeContent(respMap)
	if content == "" {
		return nil, fmt.Errorf("empty response from judge")
	}

	value, reason, err := parseScoreResponse(content, cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to parse judge score: %w", err)
	}

	return &ScoreResult{
		Name:   cfg.Name,
		Value:  value,
		Reason: reason,
	}, nil
}

// buildJudgePrompt performs {{variable}} substitution on the eval_prompt template.
func buildJudgePrompt(template string, input, output, expectedOutput interface{}, retrievedContext string) string {
	inputJSON, _ := json.Marshal(input)
	outputJSON, _ := json.Marshal(output)
	expectedJSON, _ := json.Marshal(expectedOutput)

	contextStr := retrievedContext
	if contextStr == "" {
		contextStr = string(inputJSON)
	}

	result := template
	result = strings.ReplaceAll(result, "{{input}}", string(inputJSON))
	result = strings.ReplaceAll(result, "{{output}}", string(outputJSON))
	result = strings.ReplaceAll(result, "{{expected_output}}", string(expectedJSON))
	result = strings.ReplaceAll(result, "{{context}}", contextStr)

	return result
}

// parseScoreResponse extracts score + reason from the JSON response.
func parseScoreResponse(content string, cfg ScoreConfig) (interface{}, string, error) {
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		return nil, "", fmt.Errorf("invalid JSON from judge: %w", err)
	}

	rawScore, ok := parsed["score"]
	if !ok {
		return nil, "", fmt.Errorf("judge response missing 'score' field")
	}

	reason, _ := parsed["reason"].(string)

	switch strings.ToUpper(cfg.DataType) {
	case "BOOLEAN":
		return coerceToBool(rawScore), reason, nil
	case "NUMERIC":
		val, err := coerceToFloat(rawScore)
		if err != nil {
			return nil, reason, fmt.Errorf("could not parse numeric score: %w", err)
		}
		if cfg.MinValue != nil && val < *cfg.MinValue {
			val = *cfg.MinValue
		}
		if cfg.MaxValue != nil && val > *cfg.MaxValue {
			val = *cfg.MaxValue
		}
		return val, reason, nil
	case "CATEGORICAL":
		s := fmt.Sprintf("%v", rawScore)
		return s, reason, nil
	default:
		// For llm_judge or any other type, try numeric first, fall back to raw
		val, err := coerceToFloat(rawScore)
		if err == nil {
			if cfg.MinValue != nil && val < *cfg.MinValue {
				val = *cfg.MinValue
			}
			if cfg.MaxValue != nil && val > *cfg.MaxValue {
				val = *cfg.MaxValue
			}
			return val, reason, nil
		}
		return rawScore, reason, nil
	}
}

// resolveEvalModel determines which model to use for scoring.
func (r *Runner) resolveEvalModel(ctx context.Context, tenantID, configModel string) (string, error) {
	if configModel != "" {
		return configModel, nil
	}

	if cached, ok := evalModelCache.get(tenantID); ok {
		return cached, nil
	}

	url := evalRunnerGatewayURL()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/v1/models", nil)
	if err != nil {
		return "", fmt.Errorf("failed to build models request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if key := os.Getenv("MF_EVAL_RUNNER_API_KEY"); key != "" {
		httpReq.Header.Set("x-mf-api-key", key)
	} else {
		httpReq.Header.Set("Sec-Fetch-Site", "same-origin")
	}

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("models request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("models request failed (%d): %s", resp.StatusCode, string(respBody))
	}

	var respMap map[string]interface{}
	if err := json.Unmarshal(respBody, &respMap); err != nil {
		return "", fmt.Errorf("failed to parse models response: %w", err)
	}

	data, ok := respMap["data"].([]interface{})
	if !ok || len(data) == 0 {
		return "", fmt.Errorf("no models available for tenant %s", tenantID)
	}

	first, ok := data[0].(map[string]interface{})
	if !ok {
		return "", fmt.Errorf("invalid model entry format")
	}

	model, ok := first["id"].(string)
	if !ok || model == "" {
		return "", fmt.Errorf("model entry has no id")
	}

	logger.WithFields("tenant_id", tenantID, "model", model).Info("eval_runner: resolved eval model")
	evalModelCache.set(tenantID, model)
	return model, nil
}

// extractJudgeContent extracts the text content from a chat completion response.
func extractJudgeContent(resp map[string]interface{}) string {
	choices, ok := resp["choices"].([]interface{})
	if !ok || len(choices) == 0 {
		return ""
	}
	choice, ok := choices[0].(map[string]interface{})
	if !ok {
		return ""
	}
	msg, ok := choice["message"].(map[string]interface{})
	if !ok {
		return ""
	}
	content, _ := msg["content"].(string)
	return content
}

func coerceToBool(v interface{}) bool {
	switch val := v.(type) {
	case bool:
		return val
	case float64:
		return val != 0
	case string:
		b, _ := strconv.ParseBool(val)
		return b
	default:
		return false
	}
}

func coerceToFloat(v interface{}) (float64, error) {
	switch val := v.(type) {
	case float64:
		return val, nil
	case int:
		return float64(val), nil
	case string:
		return strconv.ParseFloat(val, 64)
	case bool:
		if val {
			return 1.0, nil
		}
		return 0.0, nil
	default:
		return 0, fmt.Errorf("cannot convert %T to float64", v)
	}
}
