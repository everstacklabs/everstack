package gateway

import "time"

// MessageRole represents who authored a message in a conversation.
type MessageRole string

const (
	RoleSystem    MessageRole = "system"
	RoleUser      MessageRole = "user"
	RoleAssistant MessageRole = "assistant"
	RoleFunction  MessageRole = "function"
	RoleTool      MessageRole = "tool"
)

// ContentPart represents a single piece of content within a message.
// Types can be: "text", "image_url", etc.
type ContentPart struct {
	Type         string  `json:"type"`
	Text         *string `json:"text,omitempty"`
	ImageURL     *string `json:"image_url,omitempty"`
	FileID       *string `json:"file_id,omitempty"`
	ToolCallID   *string `json:"tool_call_id,omitempty"`
	FunctionCall *string `json:"function_call,omitempty"`
}

// ToolCall represents a tool call from the model.
type ToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"` // "function"
	Function ToolCallFunction `json:"function"`
}

// ToolCallFunction contains the function name and arguments.
type ToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // JSON string
}

// Message represents a chat message with potentially multi-part content (text, images, etc.).
type Message struct {
	Role       MessageRole   `json:"role"`
	Content    []ContentPart `json:"content"`
	ToolCalls  []ToolCall    `json:"tool_calls,omitempty"`  // Tool calls from assistant
	ToolCallID string        `json:"tool_call_id,omitempty"` // For tool response messages
}

// SamplingParams configures how models should sample tokens.
type SamplingParams struct {
	Temperature         float64  `json:"temperature,omitempty"`
	TopP                float64  `json:"top_p,omitempty"`
	MaxTokens           int      `json:"max_tokens,omitempty"`
	MaxCompletionTokens int      `json:"max_completion_tokens,omitempty"`
	Stop                []string `json:"stop,omitempty"`
	FrequencyPenalty    float64  `json:"frequency_penalty,omitempty"`
	PresencePenalty     float64  `json:"presence_penalty,omitempty"`
}

// TokenDetails provides detailed breakdown of token usage.
// Different providers expose different subsets of these fields.
type TokenDetails struct {
	CachedTokens    int `json:"cached_tokens,omitempty"`    // OpenAI/Anthropic prompt caching
	ReasoningTokens int `json:"reasoning_tokens,omitempty"` // o1/o3 reasoning models
	AudioTokens     int `json:"audio_tokens,omitempty"`     // Multimodal audio input/output
	TextTokens      int `json:"text_tokens,omitempty"`      // Text-only tokens (when audio is separate)
	ImageTokens     int `json:"image_tokens,omitempty"`     // Vision model image tokens
}

// Usage describes token usage for a request.
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	// Detailed breakdown (optional, provider-specific)
	PromptDetails     *TokenDetails `json:"prompt_tokens_details,omitempty"`
	CompletionDetails *TokenDetails `json:"completion_tokens_details,omitempty"`
}

// Choice represents a single non-streaming choice from the model.
type Choice struct {
	Index        int     `json:"index"`
	Message      Message `json:"message"`
	FinishReason string  `json:"finish_reason,omitempty"`
}

// ChoiceDelta represents a streaming delta for a single choice index.
type ChoiceDelta struct {
	Index        int     `json:"index"`
	Delta        Message `json:"delta"`
	FinishReason string  `json:"finish_reason,omitempty"`
}

// ToolDefinition defines a tool that the model can use.
type ToolDefinition struct {
	Type     string               `json:"type"` // "function"
	Function ToolFunctionDef      `json:"function"`
}

// ToolFunctionDef defines a function that can be called.
type ToolFunctionDef struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	Parameters  map[string]interface{} `json:"parameters,omitempty"` // JSON Schema
}

// ChatCompletionRequest is the normalized chat request shape across providers.
type ChatCompletionRequest struct {
	Model      string                 `json:"model"`
	Messages   []Message              `json:"messages"`
	Tools      []ToolDefinition       `json:"tools,omitempty"`       // Available tools
	ToolChoice interface{}            `json:"tool_choice,omitempty"` // "auto", "none", or specific tool
	Sampling   SamplingParams         `json:"sampling,omitempty"`
	Stream     bool                   `json:"stream,omitempty"`
	Metadata   map[string]interface{} `json:"metadata,omitempty"`
}

// ChatCompletionResponse is the normalized non-streaming response shape.
type ChatCompletionResponse struct {
	ID      string    `json:"id"`
	Created time.Time `json:"created"`
	Model   string    `json:"model"`
	Choices []Choice  `json:"choices"`
	Usage   Usage     `json:"usage"`
}

// ChatResponseChunk is the normalized streaming chunk shape.
type ChatResponseChunk struct {
	ID      string        `json:"id"`
	Created time.Time     `json:"created"`
	Model   string        `json:"model"`
	Choices []ChoiceDelta `json:"choices"`
	Usage   *Usage        `json:"usage,omitempty"` // Some providers send usage in the final chunk
}

// EmbeddingsRequest represents a single embedding generation request.
type EmbeddingsRequest struct {
	Model    string                 `json:"model"`
	Input    string                 `json:"input"`
	Metadata map[string]interface{} `json:"metadata,omitempty"`
}

// EmbeddingsResponse is a normalized embedding output.
type EmbeddingsResponse struct {
	Embedding []float64 `json:"embedding"`
	Model     string    `json:"model,omitempty"`
	Usage     *Usage    `json:"usage,omitempty"` // Token usage for billing
}
