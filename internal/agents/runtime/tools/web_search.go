package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

// WebSearchHandler handles the web_search synthetic tool using the Brave Search API.
type WebSearchHandler struct {
	APIKey     string
	HTTPClient *http.Client
}

func (h *WebSearchHandler) Name() string { return "web_search" }

func (h *WebSearchHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "web_search",
			Description: "Search the web for current information, documentation, tutorials, or solutions. Returns titles, URLs, and snippets from top results.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"query": map[string]interface{}{
						"type":        "string",
						"description": "The search query.",
					},
					"max_results": map[string]interface{}{
						"type":        "integer",
						"description": "Maximum number of results to return (default: 5, max: 10).",
					},
				},
				"required": []string{"query"},
			},
		},
	}
}

type braveSearchResponse struct {
	Web struct {
		Results []struct {
			Title       string `json:"title"`
			URL         string `json:"url"`
			Description string `json:"description"`
		} `json:"results"`
	} `json:"web"`
}

func (h *WebSearchHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	query, _ := args["query"].(string)
	if query == "" {
		return "", fmt.Errorf("query is required")
	}

	maxResults := 5
	if m, ok := args["max_results"].(float64); ok && m > 0 {
		maxResults = int(m)
		if maxResults > 10 {
			maxResults = 10
		}
	}

	reqURL := fmt.Sprintf("https://api.search.brave.com/res/v1/web/search?q=%s&count=%d",
		url.QueryEscape(query), maxResults)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := h.HTTPClient.Do(req)
	if err != nil {
		return fmt.Sprintf("Web search failed: %s", err.Error()), nil
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024)) // 512KB limit
	if err != nil {
		return fmt.Sprintf("Failed to read search response: %s", err.Error()), nil
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Sprintf("Web search API returned status %d: %s", resp.StatusCode, string(body)), nil
	}

	var searchResp braveSearchResponse
	if err := json.Unmarshal(body, &searchResp); err != nil {
		return fmt.Sprintf("Failed to parse search response: %s", err.Error()), nil
	}

	results := searchResp.Web.Results
	if len(results) == 0 {
		return fmt.Sprintf("No results found for %q.", query), nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Found %d results for %q:\n\n", len(results), query))
	for i, r := range results {
		sb.WriteString(fmt.Sprintf("%d. **%s** (%s)\n   %s\n\n", i+1, r.Title, r.URL, r.Description))
	}

	return sb.String(), nil
}
