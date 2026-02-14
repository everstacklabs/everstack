/**
 * @everstack/everstack - Everstack Node.js SDK
 *
 * OpenAI-style SDK for the Everstack AI Gateway with type-safe model selection.
 *
 * @example
 * ```typescript
 * import Everstack from '@everstack/everstack';
 *
 * const client = new Everstack({ apiKey: 'pk_...' });
 *
 * const response = await client.chat.completions.create({
 *   model: '@openai/gpt-4o',
 *   messages: [{ role: 'user', content: 'Hello!' }],
 * });
 *
 * console.log(response.choices[0].message.content);
 * ```
 *
 * @packageDocumentation
 */

// Main client
export { Everstack, type EverstackOptions } from "./client.js";
export { Everstack as default } from "./client.js";

// OpenAI SDK compatibility
export {
    createHeaders,
    createOpenAIConfig,
    EVERSTACK_GATEWAY_URL,
    type HeaderOptions,
} from "./compat.js";

// Errors
export {
    APIError,
    AuthenticationError,
    ConnectionError,
    InternalServerError,
    InvalidModelError,
    NotFoundError,
    PermissionDeniedError,
    EverstackError,
    RateLimitError,
    ServiceUnavailableError,
    TimeoutError,
} from "./errors.js";

// Types
export type {
    // Common
    ContentPart,
    FinishReason,
    FunctionDefinition,
    MessageContent,
    ResponseFormat,
    ResponseFormatType,
    Role,
    Tool,
    ToolCall,
    ToolChoice,
    Usage,
    // Chat
    AssistantMessage,
    ChatCompletionChoice,
    ChatCompletionChunk,
    ChatCompletionChunkChoice,
    ChatCompletionDelta,
    ChatCompletionParams,
    ChatCompletionResponse,
    ChatMessage,
    FallbackInfo,
    Message,
    SystemMessage,
    ToolMessage,
    UserMessage,
    // Embeddings
    EmbeddingData,
    EmbeddingEncodingFormat,
    EmbeddingInput,
    EmbeddingsParams,
    EmbeddingsResponse,
    // Models
    AllModels,
    AnthropicModel,
    CohereModel,
    GoogleModel,
    HuggingfaceModel,
    MistralModel,
    Model,
    ModelMetadata,
    ModelsListResponse,
    OpenaiModel,
    OpenrouterModel,
    Provider,
    // Memory
    AddDocumentsParams,
    AddDocumentsResponse,
    AnalyticsBucket,
    AnalyticsSummary,
    CollectionStat,
    CreateCollectionParams,
    CreateCollectionResponse,
    DeleteCollectionResponse,
    DeleteDocumentResponse,
    DocumentInput,
    ListCollectionsResponse,
    MemoryCollection,
    QueryParams,
    QueryResponse,
    SearchResult,
} from "./types/index.js";

// Model utilities
export {
    allModels,
    getModelMetadata,
    getModelsByProvider,
    isValidModel,
    modelMetadata,
    parseModelId,
    providers,
} from "./types/index.js";

// Resources (for advanced usage)
export { Chat, Completions } from "./resources/chat.js";
export { Embeddings } from "./resources/embeddings.js";
export { Memory, Collections } from "./resources/memory.js";
export { Models } from "./resources/models.js";
