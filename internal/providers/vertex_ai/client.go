package vertex_ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/correlation"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/providers/anthropic"
	"github.com/everstacklabs/everstack/internal/providers/google"
	"github.com/everstacklabs/everstack/internal/providers/google/geminiusage"
	"github.com/everstacklabs/everstack/internal/providers/google/geminiwire"
	clientx "github.com/everstacklabs/everstack/internal/providers/httpclient"
	"github.com/everstacklabs/everstack/internal/providers/openai"
	"github.com/everstacklabs/everstack/internal/providers/ratelimit"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	"golang.org/x/oauth2"
	googleoauth "golang.org/x/oauth2/google"
)

const vertexScope = "https://www.googleapis.com/auth/cloud-platform"

type Provider struct {
	cfg         Config
	client      *http.Client
	unaryClient *http.Client
	tokenSource oauth2.TokenSource
}

type vertexToolDecl struct {
	FunctionDeclarations []vertexFuncDecl `json:"functionDeclarations,omitempty"`
}

type vertexFuncDecl struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	Parameters  map[string]interface{} `json:"parameters,omitempty"`
}

type vertexRequest struct {
	SystemInstruction *geminiwire.Content    `json:"systemInstruction,omitempty"`
	Contents          []geminiwire.Content   `json:"contents"`
	Tools             []vertexToolDecl       `json:"tools,omitempty"`
	ToolConfig        map[string]interface{} `json:"toolConfig,omitempty"`
	GenerationConfig  map[string]interface{} `json:"generationConfig,omitempty"`
}

type vertexResponse struct {
	Candidates []struct {
		FinishReason string `json:"finishReason"`
		Content      struct {
			Parts []struct {
				Text             string                   `json:"text,omitempty"`
				ThoughtSignature string                   `json:"thoughtSignature,omitempty"`
				FunctionCall     *geminiwire.FunctionCall `json:"functionCall,omitempty"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
	PromptFeedback geminiwire.PromptFeedback `json:"promptFeedback"`
	UsageMetadata  geminiusage.Metadata      `json:"usageMetadata"`
}

// finishReason is the gateway finish reason the response carries, or "".
// A blocked prompt has no candidates and a promptFeedback.blockReason.
func (r vertexResponse) finishReason() string {
	if len(r.Candidates) > 0 {
		return geminiwire.FinishReason(r.Candidates[0].FinishReason)
	}
	if r.PromptFeedback.BlockReason != "" {
		return "content_filter"
	}
	return ""
}

func NewProvider(cfg Config) (*Provider, error) {
	cli := clientx.Default()
	if cfg.HTTPClient != nil {
		c := *cfg.HTTPClient
		cli = &c
	}
	if cli.Transport == nil {
		cli.Transport = http.DefaultTransport
	}
	cli.Transport = attrs.NewInstrumentedTransport(cli.Transport, "vertex-ai")

	unary := cli
	if cfg.HTTPClient == nil {
		unary = clientx.Unary()
		unary.Transport = attrs.NewInstrumentedTransport(unary.Transport, "vertex-ai")
	}
	ts := cfg.TokenSource
	if ts == nil {
		var err error
		ts, err = buildTokenSource(cfg.Credentials)
		if err != nil {
			return nil, err
		}
	}

	return &Provider{cfg: cfg, client: cli, unaryClient: unary, tokenSource: ts}, nil
}

func (p *Provider) Name() string { return "vertex-ai" }

func (p *Provider) SupportsModel(model string) bool {
	if len(p.cfg.SupportedModels) == 0 {
		name := strings.ToLower(model)
		return strings.Contains(name, "gemini") || strings.Contains(name, "claude") || strings.Contains(name, "llama") || strings.Contains(name, "mistral") || strings.Contains(name, "codestral")
	}
	model = strings.ToLower(model)
	for _, m := range p.cfg.SupportedModels {
		if strings.ToLower(m) == model {
			return true
		}
	}
	return false
}

func (p *Provider) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	partner, model, err := p.partnerProvider(req.Model, false)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	if partner != nil {
		requested := req.Model
		req.Model = model
		resp, err := partner.Chat(ctx, req)
		if err == nil {
			resp.Model = requested
		}
		return resp, err
	}
	body, endpoint, err := p.buildGeminiRequest(req, false)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	if err := p.setHeaders(ctx, httpReq.Header); err != nil {
		return gw.ChatCompletionResponse{}, err
	}

	cid := correlation.GetCorrelationID(ctx)
	logger.WithFields("provider", p.Name(), "endpoint", endpoint, "model", req.Model, "stream", false, "tools", len(req.Tools), "correlation_id", cid).Info("provider request issued")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	defer resp.Body.Close()
	ratelimit.GlobalMonitor.Update(ratelimit.ParseHeaders(resp.Header, p.Name(), req.Model))
	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return gw.ChatCompletionResponse{}, geminiwire.UpstreamError(p.Name(), resp.StatusCode, bodyBytes)
	}
	var vr vertexResponse
	if err := json.NewDecoder(resp.Body).Decode(&vr); err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	return toGatewayResponse(vr, req.Model), nil
}

func (p *Provider) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	partner, model, err := p.partnerProvider(req.Model, true)
	if err != nil {
		return err
	}
	if partner != nil {
		requested := req.Model
		req.Model = model
		return partner.ChatStream(ctx, req, func(chunk gw.ChatResponseChunk) error {
			chunk.Model = requested
			return onChunk(chunk)
		})
	}
	body, endpoint, err := p.buildGeminiRequest(req, true)
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if err := p.setHeaders(ctx, httpReq.Header); err != nil {
		return err
	}

	cid := correlation.GetCorrelationID(ctx)
	logger.WithFields("provider", p.Name(), "endpoint", endpoint, "model", req.Model, "stream", true, "tools", len(req.Tools), "correlation_id", cid).Info("provider stream request issued")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	ratelimit.GlobalMonitor.Update(ratelimit.ParseHeaders(resp.Header, p.Name(), req.Model))
	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return geminiwire.UpstreamError(p.Name(), resp.StatusCode, bodyBytes)
	}

	reader := bufio.NewReader(resp.Body)
	sawFinish := false
	nextToolID := 0
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			s := strings.TrimSpace(line)
			if s == "" || !strings.HasPrefix(s, "data:") {
				if err != nil {
					break
				}
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(s, "data:"))
			var partial vertexResponse
			if jsonErr := json.Unmarshal([]byte(data), &partial); jsonErr != nil {
				if err != nil {
					break
				}
				continue
			}
			chunk := chunkFromVertex(partial, req.Model, nextToolID)
			if len(chunk.Choices) > 0 {
				nextToolID += len(chunk.Choices[0].Delta.ToolCalls)
			}
			if finish := partial.finishReason(); finish != "" {
				if finish == "stop" && nextToolID > 0 {
					finish = "tool_calls"
				}
				sawFinish = true
				if len(chunk.Choices) == 0 {
					chunk.Choices = []gw.ChoiceDelta{{Index: 0, Delta: gw.Message{Role: gw.RoleAssistant}}}
				}
				chunk.Choices[0].FinishReason = finish
			}
			if len(chunk.Choices) == 0 && chunk.Usage == nil {
				continue
			}
			if err := onChunk(chunk); err != nil {
				return err
			}
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			return err
		}
	}
	if !sawFinish {
		// Cut off before a finish reason: an aborted stream, not a
		// completed one.
		return geminiwire.ErrStreamTruncated(p.Name())
	}
	return nil
}

func (p *Provider) Embed(ctx context.Context, req gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	return gw.EmbeddingsResponse{}, gw.ErrNotSupported{Operation: "embed", Provider: p.Name()}
}

func buildTokenSource(creds string) (oauth2.TokenSource, error) {
	creds = strings.TrimSpace(creds)
	if clientx.PublicEndpointsRequired() {
		return buildManagedTokenSource(creds)
	}
	if creds == "" {
		defaultCreds, err := googleoauth.FindDefaultCredentials(context.Background(), vertexScope)
		if err != nil {
			return nil, fmt.Errorf("load default vertex credentials: %w", err)
		}
		return defaultCreds.TokenSource, nil
	}
	if strings.HasPrefix(creds, "{") {
		googleCreds, err := googleoauth.CredentialsFromJSON(context.Background(), []byte(creds), vertexScope)
		if err != nil {
			return nil, fmt.Errorf("parse vertex credentials json: %w", err)
		}
		return googleCreds.TokenSource, nil
	}
	return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: creds, TokenType: "Bearer"}), nil
}

// buildManagedTokenSource is buildTokenSource for gateways serving more than
// one tenant, where the credential is tenant-supplied and the oauth2 library
// acts on what it says:
//
//   - external_account credentials name a URL or file to read a subject token
//     from, then send it to a token URL of the tenant's choosing, so they could
//     read internal services and local files such as the pod's service account
//     token. Only service_account is accepted.
//   - token_uri is tenant-chosen too, so token requests use the guarded client.
//   - An empty credential would fall back to the platform's own identity.
func buildManagedTokenSource(creds string) (oauth2.TokenSource, error) {
	if creds == "" {
		return nil, fmt.Errorf("vertex credentials are required")
	}
	if !strings.HasPrefix(creds, "{") {
		return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: creds, TokenType: "Bearer"}), nil
	}
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, clientx.Unary())
	googleCreds, err := googleoauth.CredentialsFromJSONWithType(ctx, []byte(creds), googleoauth.ServiceAccount, vertexScope)
	if err != nil {
		return nil, fmt.Errorf("vertex credentials must be a service account key: %w", err)
	}
	return googleCreds.TokenSource, nil
}

func (p *Provider) setHeaders(ctx context.Context, h http.Header) error {
	tok, err := p.tokenSource.Token()
	if err != nil {
		return fmt.Errorf("vertex token: %w", err)
	}
	h.Set("Authorization", "Bearer "+tok.AccessToken)
	h.Set("Content-Type", "application/json")
	return nil
}

func (p *Provider) buildGeminiRequest(req gw.ChatCompletionRequest, stream bool) ([]byte, string, error) {
	genConfig := make(map[string]interface{})
	if req.Sampling.Temperature > 0 || req.Sampling.TemperatureConfigured {
		genConfig["temperature"] = req.Sampling.Temperature
	}
	if req.Sampling.MaxCompletionTokens > 0 {
		genConfig["maxOutputTokens"] = req.Sampling.MaxCompletionTokens
	} else if req.Sampling.MaxTokens > 0 {
		genConfig["maxOutputTokens"] = req.Sampling.MaxTokens
	}
	if req.Sampling.TopP > 0 || req.Sampling.TopPConfigured {
		genConfig["topP"] = req.Sampling.TopP
	}
	if req.Sampling.TopK != nil {
		genConfig["topK"] = *req.Sampling.TopK
	}
	// Gemini on Vertex takes the same thinkingConfig as the Gemini API. Other
	// publishers (Claude, Llama, Mistral) and Gemini generations without
	// thinking are left exactly as they were.
	if supportsGeminiThinking(req.Model) {
		google.ApplyThinkingConfig(genConfig, req.Sampling)
	}
	if len(req.Sampling.Stop) > 0 {
		genConfig["stopSequences"] = req.Sampling.Stop
	}
	contents, system, err := geminiwire.Messages(req.Messages, geminiwire.Vertex)
	if err != nil {
		return nil, "", err
	}
	vr := vertexRequest{
		SystemInstruction: system,
		Contents:          contents,
		Tools:             convertTools(req.Tools),
		ToolConfig:        geminiwire.ToolConfig(req.ToolChoice),
		GenerationConfig:  genConfig,
	}
	body, _ := json.Marshal(vr)
	endpoint, err := buildEndpoint(p.cfg.BaseURL, req.Model, stream)
	return body, endpoint, err
}

func convertTools(tools []gw.ToolDefinition) []vertexToolDecl {
	if len(tools) == 0 {
		return nil
	}
	decls := make([]vertexFuncDecl, 0, len(tools))
	for _, t := range tools {
		decls = append(decls, vertexFuncDecl{Name: t.Function.Name, Description: t.Function.Description, Parameters: t.Function.Parameters})
	}
	return []vertexToolDecl{{FunctionDeclarations: decls}}
}

func buildEndpoint(baseURL string, model string, stream bool) (string, error) {
	root := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	u, err := url.Parse(root)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(root, "{}") {
		return "", fmt.Errorf("vertex-ai base_url must be a concrete Vertex AI project/location root")
	}
	if scope, _, full := strings.Cut(model, "/publishers/"); full && !strings.HasSuffix(u.Path, "/"+scope) {
		return "", geminiwire.InvalidRequest("Vertex model resource must belong to the configured project and location")
	}
	path := resolveModelPath(model)
	parts := strings.Split(path, "/")
	if len(parts) != 4 || parts[0] != "publishers" || parts[2] != "models" || !modelID.MatchString(parts[3]) {
		return "", geminiwire.InvalidRequest("invalid Vertex publisher model ID")
	}
	switch parts[1] {
	case "google":
		if stream {
			return root + "/" + path + ":streamGenerateContent?alt=sse", nil
		}
		return root + "/" + path + ":generateContent", nil
	case "anthropic", "mistralai":
		if parts[1] == "anthropic" {
			path = strings.TrimSuffix(path, "@default")
		}
		if stream {
			return root + "/" + path + ":streamRawPredict", nil
		}
		return root + "/" + path + ":rawPredict", nil
	case "meta":
		u.Path = strings.Replace(u.Path, "/v1/projects/", "/v1beta1/projects/", 1) + "/endpoints/openapi/chat/completions"
		return u.String(), nil
	default:
		return "", geminiwire.InvalidRequest("unsupported Vertex model publisher")
	}
}

var modelID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.@-]*$`)

// partnerProvider selects the publisher's request and response protocol.
func (p *Provider) partnerProvider(model string, stream bool) (gw.ChatProvider, string, error) {
	if isGooglePublisher(model) {
		return nil, model, nil
	}
	endpoint, err := buildEndpoint(p.cfg.BaseURL, model, stream)
	if err != nil {
		return nil, "", err
	}
	token, err := p.tokenSource.Token()
	if err != nil {
		return nil, "", fmt.Errorf("vertex token: %w", err)
	}
	path := strings.Split(resolveModelPath(model), "/")
	client := p.unaryClient
	if stream {
		client = p.client
	}
	id := path[3]
	switch path[1] {
	case "anthropic":
		return anthropic.NewVertexMessages(endpoint, token.AccessToken, client), id, nil
	case "meta":
		id = "meta/" + id
	}
	return openai.NewHostedChat(p.Name(), endpoint, token.AccessToken, client), id, nil
}

// isGooglePublisher reports whether a model id resolves to a Google
// (Gemini) model on Vertex.
func isGooglePublisher(model string) bool {
	return strings.HasPrefix(resolveModelPath(model), "publishers/google/")
}

// supportsGeminiThinking reports whether a model id is a Google model that
// accepts thinkingConfig. Gemini 1.x and 2.0 predate thinking: they used to
// ignore reasoning fields silently, and sending thinkingConfig to them would
// turn a working call into an upstream 400, so they keep getting none.
func supportsGeminiThinking(model string) bool {
	if !isGooglePublisher(model) {
		return false
	}
	name := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	return !strings.HasPrefix(name, "gemini-1.") && !strings.HasPrefix(name, "gemini-2.0")
}

func resolveModelPath(model string) string {
	model = strings.TrimSpace(model)
	if strings.HasPrefix(model, "publishers/") {
		return model
	}
	if _, path, ok := strings.Cut(model, "/publishers/"); ok {
		return "publishers/" + path
	}
	if pub, id, ok := strings.Cut(model, "/"); ok {
		return "publishers/" + pub + "/models/" + id
	}
	publisher := "google"
	lower := strings.ToLower(model)
	switch {
	case strings.HasPrefix(lower, "claude"):
		publisher = "anthropic"
	case strings.Contains(lower, "llama"):
		publisher = "meta"
	case strings.Contains(lower, "mistral") || strings.Contains(lower, "codestral"):
		publisher = "mistralai"
	}
	return "publishers/" + publisher + "/models/" + model
}

func toGatewayResponse(resp vertexResponse, model string) gw.ChatCompletionResponse {
	chunk := chunkFromVertex(resp, model, 0)
	message := gw.Message{Role: gw.RoleAssistant}
	finishReason := resp.finishReason()
	if len(chunk.Choices) > 0 {
		message = chunk.Choices[0].Delta
		if len(message.ToolCalls) > 0 && (finishReason == "" || finishReason == "stop") {
			finishReason = "tool_calls"
		}
	}
	if finishReason == "" {
		finishReason = "stop"
	}
	usage := gw.Usage{}
	if chunk.Usage != nil {
		usage = *chunk.Usage
	}
	return gw.ChatCompletionResponse{ID: fmt.Sprintf("vertex-%d", time.Now().UnixNano()), Created: time.Now().UTC(), Model: model, Choices: []gw.Choice{{Index: 0, Message: message, FinishReason: finishReason}}, Usage: usage}
}

func chunkFromVertex(resp vertexResponse, model string, nextToolID int) gw.ChatResponseChunk {
	chunk := gw.ChatResponseChunk{ID: fmt.Sprintf("vertex-%d", time.Now().UnixNano()), Created: time.Now().UTC(), Model: model}
	if len(resp.Candidates) > 0 {
		var content string
		var toolCalls []gw.ToolCall
		for _, part := range resp.Candidates[0].Content.Parts {
			if part.Text != "" {
				content += part.Text
			}
			if part.FunctionCall != nil {
				toolCalls = append(toolCalls, part.FunctionCall.GatewayCall(nextToolID, part.ThoughtSignature))
				nextToolID++
			}
		}
		msg := gw.Message{Role: gw.RoleAssistant, ToolCalls: toolCalls}
		if content != "" {
			msg.Content = []gw.ContentPart{gw.Text(content)}
		}
		chunk.Choices = []gw.ChoiceDelta{{Index: 0, Delta: msg}}
	}
	if resp.UsageMetadata.TotalTokenCount > 0 {
		usage := resp.UsageMetadata.ToUsage()
		chunk.Usage = &usage
	}
	return chunk
}
