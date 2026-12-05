// Package everstack provides the official Go SDK for the Everstack AI platform.
//
// # Quick Start
//
//	client := everstack.NewClient(os.Getenv("EVERSTACK_API_KEY"), everstack.WithBaseURL("https://<instance>.<region>.everstack.ai"))
//	resp, err := client.Chat.Completions.Create(ctx, &everstack.ChatCompletionParams{
//	    Model:    "@openai/gpt-4o",
//	    Messages: []everstack.Message{{Role: "user", Content: "Hello!"}},
//	})
//	fmt.Println(resp.Choices[0].Message.Content)
package everstack

import (
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is the historical gateway address.
	// Deprecated: admin-only host; not reachable for customers. Configure your instance URL instead.
	DefaultBaseURL = "https://gateway.everstack.ai"
	defaultTimeout = 60 * time.Second
)

// Client is the Everstack API client.
type Client struct {
	Chat          *ChatResource
	Embeddings    *EmbeddingsResource
	Models        *ModelsResource
	Audio         *AudioResource
	Images        *ImagesResource
	Moderations   *ModerationsResource
	Rerank        *RerankResource
	Decisions     *DecisionsResource
	Responses     *ResponsesResource
	Agents        *AgentsResource
	Datasets      *DatasetsResource
	Evaluations   *EvaluationsResource
	Memory        *MemoryResource
	Observability *ObservabilityResource
	Traces        *TracesResource
	Identity      *IdentityResource
	Channels      *ChannelsResource
	Issues        *IssuesResource
	OpenAIAgents  *OpenAIAgentsResource

	transport *Transport
}

// NewClient creates a new Everstack client with the given API key and options.
func NewClient(apiKey string, opts ...Option) *Client {
	cfg := &config{
		apiKey:     apiKey,
		httpClient: &http.Client{},
		timeout:    defaultTimeout,
	}
	for _, opt := range opts {
		opt(cfg)
	}

	if cfg.baseURL == "" {
		cfg.baseURL = os.Getenv("EVERSTACK_BASE_URL")
	}
	if cfg.baseURL == "" {
		cfg.baseURL = os.Getenv("EVERSTACK_GATEWAY_URL")
	}
	cfg.baseURL = strings.TrimRight(cfg.baseURL, "/")
	if strings.HasSuffix(cfg.baseURL, "/openai/v1") {
		cfg.baseURL = strings.TrimSuffix(cfg.baseURL, "/openai/v1")
	} else {
		cfg.baseURL = strings.TrimSuffix(cfg.baseURL, "/v1")
	}
	cfg.baseURL = strings.TrimRight(cfg.baseURL, "/")
	if cfg.apiKey == "" {
		cfg.apiKey = os.Getenv("EVERSTACK_API_KEY")
	}

	t := newTransport(cfg)
	c := &Client{transport: t}

	c.Chat = newChatResource(t)
	c.Embeddings = &EmbeddingsResource{t: t}
	c.Models = &ModelsResource{t: t}
	c.Audio = newAudioResource(t)
	c.Images = &ImagesResource{t: t}
	c.Moderations = &ModerationsResource{t: t}
	c.Rerank = &RerankResource{t: t}
	c.Decisions = &DecisionsResource{t: t}
	c.Responses = &ResponsesResource{t: t}
	c.Agents = newAgentsResource(t)
	c.Datasets = newDatasetsResource(t)
	c.Evaluations = newEvaluationsResource(t)
	c.Memory = newMemoryResource(t)
	c.Observability = newObservabilityResource(t)
	c.Traces = newTracesResource(t)
	c.Identity = &IdentityResource{t: t}
	c.Channels = &ChannelsResource{t: t}
	c.Issues = &IssuesResource{t: t}
	c.OpenAIAgents = newOpenAIAgentsResource(t)

	return c
}
