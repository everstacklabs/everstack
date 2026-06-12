// AUTO-GENERATED FILE - DO NOT EDIT DIRECTLY
// Generated from data/catalog/models.yaml
// Last generated: 2026-06-12T10:48:20.581Z

/* eslint-disable */

/**
 * Anthropic models
 */
export type AnthropicModel =
  | "@anthropic/claude-3-5-haiku-20241022"
  | "@anthropic/claude-3-5-sonnet-20240620"
  | "@anthropic/claude-3-5-sonnet-20241022"
  | "@anthropic/claude-3-7-sonnet-20250219"
  | "@anthropic/claude-3-7-sonnet-latest"
  | "@anthropic/claude-3-haiku-20240307"
  | "@anthropic/claude-3-opus-20240229"
  | "@anthropic/claude-3-sonnet-20240229"
  | "@anthropic/claude-haiku-4-5-20251001"
  | "@anthropic/claude-opus-4-0-20250514"
  | "@anthropic/claude-opus-4-1-20250805"
  | "@anthropic/claude-opus-4-5-20251101"
  | "@anthropic/claude-opus-4-6"
  | "@anthropic/claude-opus-4-latest"
  | "@anthropic/claude-sonnet-4-20250514"
  | "@anthropic/claude-sonnet-4-5-20250929"
  | "@anthropic/claude-sonnet-4-latest";

/**
 * Cohere models
 */
export type CohereModel =
  | "@cohere/command-a-03-2025"
  | "@cohere/command-a-reasoning-08-2025"
  | "@cohere/command-a-translate-08-2025"
  | "@cohere/command-a-vision-07-2025"
  | "@cohere/command-r-08-2024"
  | "@cohere/command-r-plus-08-2024"
  | "@cohere/command-r7b-12-2024"
  | "@cohere/embed-english-light-v3.0"
  | "@cohere/embed-english-v3.0"
  | "@cohere/embed-multilingual-light-v3.0"
  | "@cohere/embed-multilingual-v3.0"
  | "@cohere/embed-v4.0"
  | "@cohere/rerank-v3.5";

/**
 * DeepSeek models
 */
export type DeepseekModel =
  | "@deepseek/deepseek-chat"
  | "@deepseek/deepseek-reasoner";

/**
 * Google models
 */
export type GoogleModel =
  | "@google/gemini-1.5-flash"
  | "@google/gemini-1.5-pro"
  | "@google/gemini-pro";

/**
 * Hugging Face models
 */
export type HuggingfaceModel =
  | "@huggingface/huggingface/gpt-3.5-turbo"
  | "@huggingface/huggingface/gpt-4"
  | "@huggingface/huggingface/gpt-4-turbo"
  | "@huggingface/huggingface/gpt-4o"
  | "@huggingface/huggingface/gpt-4o-mini"
  | "@huggingface/huggingface/text-embedding-ada-002";

/**
 * MiniMax models
 */
export type MinimaxModel =
  | "@minimax/MiniMax-M1"
  | "@minimax/MiniMax-M2"
  | "@minimax/MiniMax-M2.1"
  | "@minimax/MiniMax-M2.1-highspeed"
  | "@minimax/MiniMax-M2.5"
  | "@minimax/MiniMax-M2.5-highspeed";

/**
 * Mistral AI models
 */
export type MistralModel =
  | "@mistral/magistral-small-2509"
  | "@mistral/voxtral-small-2507";

/**
 * Moonshot AI models
 */
export type MoonshotModel =
  | "@moonshot/kimi-k2-0711-preview"
  | "@moonshot/kimi-k2-0905-preview"
  | "@moonshot/kimi-k2-thinking"
  | "@moonshot/kimi-k2-thinking-turbo"
  | "@moonshot/kimi-k2-turbo-preview"
  | "@moonshot/kimi-k2.5"
  | "@moonshot/moonshot-v1-128k"
  | "@moonshot/moonshot-v1-32k"
  | "@moonshot/moonshot-v1-8k";

/**
 * OpenAI models
 */
export type OpenaiModel =
  | "@openai/chatgpt-4o-latest"
  | "@openai/chatgpt-image-latest"
  | "@openai/gpt-3.5-turbo"
  | "@openai/gpt-3.5-turbo-16k"
  | "@openai/gpt-3.5-turbo-instruct"
  | "@openai/gpt-4"
  | "@openai/gpt-4-turbo"
  | "@openai/gpt-4-turbo-2024-04-09"
  | "@openai/gpt-4-turbo-preview"
  | "@openai/gpt-4.1"
  | "@openai/gpt-4.1-2025-04-14"
  | "@openai/gpt-4.1-mini"
  | "@openai/gpt-4.1-mini-2025-04-14"
  | "@openai/gpt-4.1-nano"
  | "@openai/gpt-4.1-nano-2025-04-14"
  | "@openai/gpt-4o"
  | "@openai/gpt-4o-2024-05-13"
  | "@openai/gpt-4o-2024-08-06"
  | "@openai/gpt-4o-2024-11-20"
  | "@openai/gpt-4o-audio-preview"
  | "@openai/gpt-4o-audio-preview-2024-12-17"
  | "@openai/gpt-4o-audio-preview-2025-06-03"
  | "@openai/gpt-4o-mini"
  | "@openai/gpt-4o-mini-2024-07-18"
  | "@openai/gpt-4o-mini-audio-preview"
  | "@openai/gpt-4o-mini-audio-preview-2024-12-17"
  | "@openai/gpt-4o-mini-realtime-preview"
  | "@openai/gpt-4o-mini-realtime-preview-2024-12-17"
  | "@openai/gpt-4o-mini-search-preview"
  | "@openai/gpt-4o-mini-search-preview-2025-03-11"
  | "@openai/gpt-4o-mini-transcribe"
  | "@openai/gpt-4o-mini-transcribe-2025-03-20"
  | "@openai/gpt-4o-mini-transcribe-2025-12-15"
  | "@openai/gpt-4o-mini-tts"
  | "@openai/gpt-4o-mini-tts-2025-03-20"
  | "@openai/gpt-4o-mini-tts-2025-12-15"
  | "@openai/gpt-4o-realtime-preview"
  | "@openai/gpt-4o-realtime-preview-2024-12-17"
  | "@openai/gpt-4o-realtime-preview-2025-06-03"
  | "@openai/gpt-4o-search-preview"
  | "@openai/gpt-4o-search-preview-2025-03-11"
  | "@openai/gpt-4o-transcribe"
  | "@openai/gpt-4o-transcribe-diarize"
  | "@openai/gpt-5"
  | "@openai/gpt-5-2025-08-07"
  | "@openai/gpt-5-chat-latest"
  | "@openai/gpt-5-codex"
  | "@openai/gpt-5-mini"
  | "@openai/gpt-5-mini-2025-08-07"
  | "@openai/gpt-5-nano"
  | "@openai/gpt-5-nano-2025-08-07"
  | "@openai/gpt-5-pro"
  | "@openai/gpt-5-pro-2025-10-06"
  | "@openai/gpt-5-search-api"
  | "@openai/gpt-5-search-api-2025-10-14"
  | "@openai/gpt-5.1"
  | "@openai/gpt-5.1-2025-11-13"
  | "@openai/gpt-5.1-chat-latest"
  | "@openai/gpt-5.1-codex"
  | "@openai/gpt-5.1-codex-max"
  | "@openai/gpt-5.1-codex-mini"
  | "@openai/gpt-5.2"
  | "@openai/gpt-5.2-2025-12-11"
  | "@openai/gpt-5.2-chat-latest"
  | "@openai/gpt-5.2-codex"
  | "@openai/gpt-5.2-pro"
  | "@openai/gpt-5.2-pro-2025-12-11"
  | "@openai/gpt-5.3-codex"
  | "@openai/gpt-5.3-codex-spark"
  | "@openai/gpt-audio"
  | "@openai/gpt-audio-2025-08-28"
  | "@openai/gpt-audio-mini"
  | "@openai/gpt-audio-mini-2025-10-06"
  | "@openai/gpt-audio-mini-2025-12-15"
  | "@openai/gpt-image-1"
  | "@openai/gpt-image-1-mini"
  | "@openai/gpt-image-1.5"
  | "@openai/gpt-realtime"
  | "@openai/gpt-realtime-2025-08-28"
  | "@openai/gpt-realtime-mini"
  | "@openai/gpt-realtime-mini-2025-10-06"
  | "@openai/gpt-realtime-mini-2025-12-15"
  | "@openai/o1"
  | "@openai/o1-2024-12-17"
  | "@openai/o1-pro"
  | "@openai/o1-pro-2025-03-19"
  | "@openai/o3"
  | "@openai/o3-2025-04-16"
  | "@openai/o3-mini"
  | "@openai/o3-mini-2025-01-31"
  | "@openai/o4-mini"
  | "@openai/o4-mini-2025-04-16"
  | "@openai/o4-mini-deep-research"
  | "@openai/o4-mini-deep-research-2025-06-26"
  | "@openai/omni-moderation-2024-09-26"
  | "@openai/omni-moderation-latest"
  | "@openai/sora-2"
  | "@openai/sora-2-pro"
  | "@openai/text-embedding-3-large"
  | "@openai/text-embedding-3-small"
  | "@openai/text-embedding-ada-002";

/**
 * OpenRouter models
 */
export type OpenrouterModel =
  | "@openrouter/openai/gpt-3.5-turbo"
  | "@openrouter/openai/gpt-4"
  | "@openrouter/openai/gpt-4-turbo"
  | "@openrouter/openai/gpt-4o"
  | "@openrouter/openai/gpt-4o-mini"
  | "@openrouter/openai/text-embedding-ada-002";

/**
 * Qwen models
 */
export type QwenModel =
  | "@qwen/qwen-vl-max"
  | "@qwen/qwen-vl-plus"
  | "@qwen/qwen2.5-72b-instruct"
  | "@qwen/qwen3-14b"
  | "@qwen/qwen3-235b-a22b"
  | "@qwen/qwen3-32b"
  | "@qwen/qwen3-8b"
  | "@qwen/qwen3-max"
  | "@qwen/qwen3-tts-flash"
  | "@qwen/qwen3-tts-instruct-flash"
  | "@qwen/qwen3-tts-vc"
  | "@qwen/qwen3-tts-vd"
  | "@qwen/qwen3.5-flash"
  | "@qwen/qwen3.5-plus"
  | "@qwen/qwq-plus"
  | "@qwen/text-embedding-v3";

/**
 * Union of all available models across all providers
 */
export type AllModels =
  | AnthropicModel
  | CohereModel
  | DeepseekModel
  | GoogleModel
  | HuggingfaceModel
  | MinimaxModel
  | MistralModel
  | MoonshotModel
  | OpenaiModel
  | OpenrouterModel
  | QwenModel;

/**
 * List of all provider identifiers
 */
export const providers = [
  "anthropic",
  "cohere",
  "deepseek",
  "google",
  "huggingface",
  "minimax",
  "mistral",
  "moonshot",
  "openai",
  "openrouter",
  "qwen",
] as const;

export type Provider = (typeof providers)[number];

/**
 * Array of all available model identifiers
 */
export const allModels: readonly AllModels[] = [
  "@anthropic/claude-3-5-haiku-20241022",
  "@anthropic/claude-3-5-sonnet-20240620",
  "@anthropic/claude-3-5-sonnet-20241022",
  "@anthropic/claude-3-7-sonnet-20250219",
  "@anthropic/claude-3-7-sonnet-latest",
  "@anthropic/claude-3-haiku-20240307",
  "@anthropic/claude-3-opus-20240229",
  "@anthropic/claude-3-sonnet-20240229",
  "@anthropic/claude-haiku-4-5-20251001",
  "@anthropic/claude-opus-4-0-20250514",
  "@anthropic/claude-opus-4-1-20250805",
  "@anthropic/claude-opus-4-5-20251101",
  "@anthropic/claude-opus-4-6",
  "@anthropic/claude-opus-4-latest",
  "@anthropic/claude-sonnet-4-20250514",
  "@anthropic/claude-sonnet-4-5-20250929",
  "@anthropic/claude-sonnet-4-latest",
  "@cohere/command-a-03-2025",
  "@cohere/command-a-reasoning-08-2025",
  "@cohere/command-a-translate-08-2025",
  "@cohere/command-a-vision-07-2025",
  "@cohere/command-r-08-2024",
  "@cohere/command-r-plus-08-2024",
  "@cohere/command-r7b-12-2024",
  "@cohere/embed-english-light-v3.0",
  "@cohere/embed-english-v3.0",
  "@cohere/embed-multilingual-light-v3.0",
  "@cohere/embed-multilingual-v3.0",
  "@cohere/embed-v4.0",
  "@cohere/rerank-v3.5",
  "@deepseek/deepseek-chat",
  "@deepseek/deepseek-reasoner",
  "@google/gemini-1.5-flash",
  "@google/gemini-1.5-pro",
  "@google/gemini-pro",
  "@huggingface/huggingface/gpt-3.5-turbo",
  "@huggingface/huggingface/gpt-4",
  "@huggingface/huggingface/gpt-4-turbo",
  "@huggingface/huggingface/gpt-4o",
  "@huggingface/huggingface/gpt-4o-mini",
  "@huggingface/huggingface/text-embedding-ada-002",
  "@minimax/MiniMax-M1",
  "@minimax/MiniMax-M2",
  "@minimax/MiniMax-M2.1",
  "@minimax/MiniMax-M2.1-highspeed",
  "@minimax/MiniMax-M2.5",
  "@minimax/MiniMax-M2.5-highspeed",
  "@mistral/magistral-small-2509",
  "@mistral/voxtral-small-2507",
  "@moonshot/kimi-k2-0711-preview",
  "@moonshot/kimi-k2-0905-preview",
  "@moonshot/kimi-k2-thinking",
  "@moonshot/kimi-k2-thinking-turbo",
  "@moonshot/kimi-k2-turbo-preview",
  "@moonshot/kimi-k2.5",
  "@moonshot/moonshot-v1-128k",
  "@moonshot/moonshot-v1-32k",
  "@moonshot/moonshot-v1-8k",
  "@openai/chatgpt-4o-latest",
  "@openai/chatgpt-image-latest",
  "@openai/gpt-3.5-turbo",
  "@openai/gpt-3.5-turbo-16k",
  "@openai/gpt-3.5-turbo-instruct",
  "@openai/gpt-4",
  "@openai/gpt-4-turbo",
  "@openai/gpt-4-turbo-2024-04-09",
  "@openai/gpt-4-turbo-preview",
  "@openai/gpt-4.1",
  "@openai/gpt-4.1-2025-04-14",
  "@openai/gpt-4.1-mini",
  "@openai/gpt-4.1-mini-2025-04-14",
  "@openai/gpt-4.1-nano",
  "@openai/gpt-4.1-nano-2025-04-14",
  "@openai/gpt-4o",
  "@openai/gpt-4o-2024-05-13",
  "@openai/gpt-4o-2024-08-06",
  "@openai/gpt-4o-2024-11-20",
  "@openai/gpt-4o-audio-preview",
  "@openai/gpt-4o-audio-preview-2024-12-17",
  "@openai/gpt-4o-audio-preview-2025-06-03",
  "@openai/gpt-4o-mini",
  "@openai/gpt-4o-mini-2024-07-18",
  "@openai/gpt-4o-mini-audio-preview",
  "@openai/gpt-4o-mini-audio-preview-2024-12-17",
  "@openai/gpt-4o-mini-realtime-preview",
  "@openai/gpt-4o-mini-realtime-preview-2024-12-17",
  "@openai/gpt-4o-mini-search-preview",
  "@openai/gpt-4o-mini-search-preview-2025-03-11",
  "@openai/gpt-4o-mini-transcribe",
  "@openai/gpt-4o-mini-transcribe-2025-03-20",
  "@openai/gpt-4o-mini-transcribe-2025-12-15",
  "@openai/gpt-4o-mini-tts",
  "@openai/gpt-4o-mini-tts-2025-03-20",
  "@openai/gpt-4o-mini-tts-2025-12-15",
  "@openai/gpt-4o-realtime-preview",
  "@openai/gpt-4o-realtime-preview-2024-12-17",
  "@openai/gpt-4o-realtime-preview-2025-06-03",
  "@openai/gpt-4o-search-preview",
  "@openai/gpt-4o-search-preview-2025-03-11",
  "@openai/gpt-4o-transcribe",
  "@openai/gpt-4o-transcribe-diarize",
  "@openai/gpt-5",
  "@openai/gpt-5-2025-08-07",
  "@openai/gpt-5-chat-latest",
  "@openai/gpt-5-codex",
  "@openai/gpt-5-mini",
  "@openai/gpt-5-mini-2025-08-07",
  "@openai/gpt-5-nano",
  "@openai/gpt-5-nano-2025-08-07",
  "@openai/gpt-5-pro",
  "@openai/gpt-5-pro-2025-10-06",
  "@openai/gpt-5-search-api",
  "@openai/gpt-5-search-api-2025-10-14",
  "@openai/gpt-5.1",
  "@openai/gpt-5.1-2025-11-13",
  "@openai/gpt-5.1-chat-latest",
  "@openai/gpt-5.1-codex",
  "@openai/gpt-5.1-codex-max",
  "@openai/gpt-5.1-codex-mini",
  "@openai/gpt-5.2",
  "@openai/gpt-5.2-2025-12-11",
  "@openai/gpt-5.2-chat-latest",
  "@openai/gpt-5.2-codex",
  "@openai/gpt-5.2-pro",
  "@openai/gpt-5.2-pro-2025-12-11",
  "@openai/gpt-5.3-codex",
  "@openai/gpt-5.3-codex-spark",
  "@openai/gpt-audio",
  "@openai/gpt-audio-2025-08-28",
  "@openai/gpt-audio-mini",
  "@openai/gpt-audio-mini-2025-10-06",
  "@openai/gpt-audio-mini-2025-12-15",
  "@openai/gpt-image-1",
  "@openai/gpt-image-1-mini",
  "@openai/gpt-image-1.5",
  "@openai/gpt-realtime",
  "@openai/gpt-realtime-2025-08-28",
  "@openai/gpt-realtime-mini",
  "@openai/gpt-realtime-mini-2025-10-06",
  "@openai/gpt-realtime-mini-2025-12-15",
  "@openai/o1",
  "@openai/o1-2024-12-17",
  "@openai/o1-pro",
  "@openai/o1-pro-2025-03-19",
  "@openai/o3",
  "@openai/o3-2025-04-16",
  "@openai/o3-mini",
  "@openai/o3-mini-2025-01-31",
  "@openai/o4-mini",
  "@openai/o4-mini-2025-04-16",
  "@openai/o4-mini-deep-research",
  "@openai/o4-mini-deep-research-2025-06-26",
  "@openai/omni-moderation-2024-09-26",
  "@openai/omni-moderation-latest",
  "@openai/sora-2",
  "@openai/sora-2-pro",
  "@openai/text-embedding-3-large",
  "@openai/text-embedding-3-small",
  "@openai/text-embedding-ada-002",
  "@openrouter/openai/gpt-3.5-turbo",
  "@openrouter/openai/gpt-4",
  "@openrouter/openai/gpt-4-turbo",
  "@openrouter/openai/gpt-4o",
  "@openrouter/openai/gpt-4o-mini",
  "@openrouter/openai/text-embedding-ada-002",
  "@qwen/qwen-vl-max",
  "@qwen/qwen-vl-plus",
  "@qwen/qwen2.5-72b-instruct",
  "@qwen/qwen3-14b",
  "@qwen/qwen3-235b-a22b",
  "@qwen/qwen3-32b",
  "@qwen/qwen3-8b",
  "@qwen/qwen3-max",
  "@qwen/qwen3-tts-flash",
  "@qwen/qwen3-tts-instruct-flash",
  "@qwen/qwen3-tts-vc",
  "@qwen/qwen3-tts-vd",
  "@qwen/qwen3.5-flash",
  "@qwen/qwen3.5-plus",
  "@qwen/qwq-plus",
  "@qwen/text-embedding-v3",
] as const;

/**
 * Metadata for a model
 */
export interface ModelMetadata {
  /** Full model identifier in @provider/model format */
  id: AllModels;
  /** Provider identifier */
  provider: Provider;
  /** Model name (without provider prefix) */
  model: string;
  /** Human-readable display name */
  displayName: string;
  /** Model capabilities */
  capabilities: readonly ("chat" | "embeddings" | "function_calling" | "vision" | "extended_thinking" | "computer_use" | "reasoning" | "rerank" | "completions" | "audio")[];
  /** Maximum context window in tokens */
  maxTokens: number;
  /** Model status */
  status: "stable" | "experimental" | "preview";
}

/**
 * Metadata for all available models
 */
export const modelMetadata: readonly ModelMetadata[] = [
  {
    id: "@anthropic/claude-3-5-haiku-20241022" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-3-5-haiku-20241022",
    displayName: "Claude 3.5 Haiku",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@anthropic/claude-3-5-sonnet-20240620" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-3-5-sonnet-20240620",
    displayName: "Claude 3.5 Sonnet (v1)",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@anthropic/claude-3-5-sonnet-20241022" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-3-5-sonnet-20241022",
    displayName: "Claude 3.5 Sonnet",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@anthropic/claude-3-7-sonnet-20250219" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-3-7-sonnet-20250219",
    displayName: "Claude 3.7 Sonnet",
    capabilities: ["chat", "function_calling", "vision", "extended_thinking"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@anthropic/claude-3-7-sonnet-latest" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-3-7-sonnet-latest",
    displayName: "Claude 3.7 Sonnet (Latest)",
    capabilities: ["chat", "function_calling", "vision", "extended_thinking"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@anthropic/claude-3-haiku-20240307" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-3-haiku-20240307",
    displayName: "Claude 3 Haiku",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@anthropic/claude-3-opus-20240229" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-3-opus-20240229",
    displayName: "Claude 3 Opus",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@anthropic/claude-3-sonnet-20240229" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-3-sonnet-20240229",
    displayName: "Claude 3 Sonnet",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@anthropic/claude-haiku-4-5-20251001" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-haiku-4-5-20251001",
    displayName: "Claude Haiku 4.5",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@anthropic/claude-opus-4-0-20250514" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-opus-4-0-20250514",
    displayName: "Claude Opus 4.0",
    capabilities: ["chat", "function_calling", "vision", "extended_thinking", "computer_use"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@anthropic/claude-opus-4-1-20250805" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-opus-4-1-20250805",
    displayName: "Claude Opus 4.1",
    capabilities: ["chat", "function_calling", "vision", "extended_thinking"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@anthropic/claude-opus-4-5-20251101" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-opus-4-5-20251101",
    displayName: "Claude Opus 4.5",
    capabilities: ["chat", "function_calling", "vision", "extended_thinking", "computer_use"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@anthropic/claude-opus-4-6" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-opus-4-6",
    displayName: "Claude Opus 4.6",
    capabilities: ["chat", "function_calling", "vision", "extended_thinking", "computer_use"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@anthropic/claude-opus-4-latest" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-opus-4-latest",
    displayName: "Claude Opus 4 (Latest)",
    capabilities: ["chat", "function_calling", "vision", "extended_thinking", "computer_use"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@anthropic/claude-sonnet-4-20250514" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-sonnet-4-20250514",
    displayName: "Claude Sonnet 4",
    capabilities: ["chat", "function_calling", "vision", "extended_thinking", "computer_use"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@anthropic/claude-sonnet-4-5-20250929" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-sonnet-4-5-20250929",
    displayName: "Claude Sonnet 4.5",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@anthropic/claude-sonnet-4-latest" as AllModels,
    provider: "anthropic" as Provider,
    model: "claude-sonnet-4-latest",
    displayName: "Claude Sonnet 4 (Latest)",
    capabilities: ["chat", "function_calling", "vision", "extended_thinking", "computer_use"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@cohere/command-a-03-2025" as AllModels,
    provider: "cohere" as Provider,
    model: "command-a-03-2025",
    displayName: "Command A",
    capabilities: ["chat", "function_calling"],
    maxTokens: 256000,
    status: "stable",
  },
  {
    id: "@cohere/command-a-reasoning-08-2025" as AllModels,
    provider: "cohere" as Provider,
    model: "command-a-reasoning-08-2025",
    displayName: "Command A Reasoning",
    capabilities: ["chat", "function_calling", "reasoning"],
    maxTokens: 256000,
    status: "stable",
  },
  {
    id: "@cohere/command-a-translate-08-2025" as AllModels,
    provider: "cohere" as Provider,
    model: "command-a-translate-08-2025",
    displayName: "Command A Translate",
    capabilities: ["chat"],
    maxTokens: 8000,
    status: "stable",
  },
  {
    id: "@cohere/command-a-vision-07-2025" as AllModels,
    provider: "cohere" as Provider,
    model: "command-a-vision-07-2025",
    displayName: "Command A Vision",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@cohere/command-r-08-2024" as AllModels,
    provider: "cohere" as Provider,
    model: "command-r-08-2024",
    displayName: "Command R",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@cohere/command-r-plus-08-2024" as AllModels,
    provider: "cohere" as Provider,
    model: "command-r-plus-08-2024",
    displayName: "Command R+",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@cohere/command-r7b-12-2024" as AllModels,
    provider: "cohere" as Provider,
    model: "command-r7b-12-2024",
    displayName: "Command R 7B",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@cohere/embed-english-light-v3.0" as AllModels,
    provider: "cohere" as Provider,
    model: "embed-english-light-v3.0",
    displayName: "Embed English Light v3",
    capabilities: ["embeddings"],
    maxTokens: 512,
    status: "stable",
  },
  {
    id: "@cohere/embed-english-v3.0" as AllModels,
    provider: "cohere" as Provider,
    model: "embed-english-v3.0",
    displayName: "Embed English v3.0",
    capabilities: ["embeddings"],
    maxTokens: 512,
    status: "stable",
  },
  {
    id: "@cohere/embed-multilingual-light-v3.0" as AllModels,
    provider: "cohere" as Provider,
    model: "embed-multilingual-light-v3.0",
    displayName: "Embed Multilingual Light v3",
    capabilities: ["embeddings"],
    maxTokens: 512,
    status: "stable",
  },
  {
    id: "@cohere/embed-multilingual-v3.0" as AllModels,
    provider: "cohere" as Provider,
    model: "embed-multilingual-v3.0",
    displayName: "Embed Multilingual v3.0",
    capabilities: ["embeddings"],
    maxTokens: 512,
    status: "stable",
  },
  {
    id: "@cohere/embed-v4.0" as AllModels,
    provider: "cohere" as Provider,
    model: "embed-v4.0",
    displayName: "Embed v4",
    capabilities: ["embeddings", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@cohere/rerank-v3.5" as AllModels,
    provider: "cohere" as Provider,
    model: "rerank-v3.5",
    displayName: "Rerank v3.5",
    capabilities: ["rerank"],
    maxTokens: 4000,
    status: "stable",
  },
  {
    id: "@deepseek/deepseek-chat" as AllModels,
    provider: "deepseek" as Provider,
    model: "deepseek-chat",
    displayName: "DeepSeek Chat",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@deepseek/deepseek-reasoner" as AllModels,
    provider: "deepseek" as Provider,
    model: "deepseek-reasoner",
    displayName: "DeepSeek Reasoner",
    capabilities: ["chat", "function_calling", "reasoning"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@google/gemini-1.5-flash" as AllModels,
    provider: "google" as Provider,
    model: "gemini-1.5-flash",
    displayName: "Gemini 1.5 Flash",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 1048576,
    status: "stable",
  },
  {
    id: "@google/gemini-1.5-pro" as AllModels,
    provider: "google" as Provider,
    model: "gemini-1.5-pro",
    displayName: "Gemini 1.5 Pro",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 1048576,
    status: "stable",
  },
  {
    id: "@google/gemini-pro" as AllModels,
    provider: "google" as Provider,
    model: "gemini-pro",
    displayName: "Gemini Pro",
    capabilities: ["chat", "function_calling"],
    maxTokens: 32768,
    status: "stable",
  },
  {
    id: "@huggingface/huggingface/gpt-3.5-turbo" as AllModels,
    provider: "huggingface" as Provider,
    model: "huggingface/gpt-3.5-turbo",
    displayName: "GPT-3.5 Turbo",
    capabilities: ["chat", "function_calling"],
    maxTokens: 16385,
    status: "stable",
  },
  {
    id: "@huggingface/huggingface/gpt-4" as AllModels,
    provider: "huggingface" as Provider,
    model: "huggingface/gpt-4",
    displayName: "GPT-4",
    capabilities: ["chat", "function_calling"],
    maxTokens: 8192,
    status: "stable",
  },
  {
    id: "@huggingface/huggingface/gpt-4-turbo" as AllModels,
    provider: "huggingface" as Provider,
    model: "huggingface/gpt-4-turbo",
    displayName: "GPT-4 Turbo",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@huggingface/huggingface/gpt-4o" as AllModels,
    provider: "huggingface" as Provider,
    model: "huggingface/gpt-4o",
    displayName: "GPT-4o",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@huggingface/huggingface/gpt-4o-mini" as AllModels,
    provider: "huggingface" as Provider,
    model: "huggingface/gpt-4o-mini",
    displayName: "GPT-4o Mini",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@huggingface/huggingface/text-embedding-ada-002" as AllModels,
    provider: "huggingface" as Provider,
    model: "huggingface/text-embedding-ada-002",
    displayName: "Text Embedding Ada 002",
    capabilities: ["embeddings"],
    maxTokens: 8191,
    status: "stable",
  },
  {
    id: "@minimax/MiniMax-M1" as AllModels,
    provider: "minimax" as Provider,
    model: "MiniMax-M1",
    displayName: "MiniMax M1",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@minimax/MiniMax-M2" as AllModels,
    provider: "minimax" as Provider,
    model: "MiniMax-M2",
    displayName: "MiniMax M2",
    capabilities: ["chat", "function_calling"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@minimax/MiniMax-M2.1" as AllModels,
    provider: "minimax" as Provider,
    model: "MiniMax-M2.1",
    displayName: "MiniMax M2.1",
    capabilities: ["chat", "function_calling"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@minimax/MiniMax-M2.1-highspeed" as AllModels,
    provider: "minimax" as Provider,
    model: "MiniMax-M2.1-highspeed",
    displayName: "MiniMax M2.1 Highspeed",
    capabilities: ["chat", "function_calling"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@minimax/MiniMax-M2.5" as AllModels,
    provider: "minimax" as Provider,
    model: "MiniMax-M2.5",
    displayName: "MiniMax M2.5",
    capabilities: ["chat", "function_calling"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@minimax/MiniMax-M2.5-highspeed" as AllModels,
    provider: "minimax" as Provider,
    model: "MiniMax-M2.5-highspeed",
    displayName: "MiniMax M2.5 Highspeed",
    capabilities: ["chat", "function_calling"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@mistral/magistral-small-2509" as AllModels,
    provider: "mistral" as Provider,
    model: "magistral-small-2509",
    displayName: "Magistral Small 1.2",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@mistral/voxtral-small-2507" as AllModels,
    provider: "mistral" as Provider,
    model: "voxtral-small-2507",
    displayName: "Voxtral Small",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@moonshot/kimi-k2-0711-preview" as AllModels,
    provider: "moonshot" as Provider,
    model: "kimi-k2-0711-preview",
    displayName: "Kimi K2 0711",
    capabilities: ["chat", "function_calling"],
    maxTokens: 131072,
    status: "stable",
  },
  {
    id: "@moonshot/kimi-k2-0905-preview" as AllModels,
    provider: "moonshot" as Provider,
    model: "kimi-k2-0905-preview",
    displayName: "Kimi K2 0905",
    capabilities: ["chat", "function_calling"],
    maxTokens: 262144,
    status: "stable",
  },
  {
    id: "@moonshot/kimi-k2-thinking" as AllModels,
    provider: "moonshot" as Provider,
    model: "kimi-k2-thinking",
    displayName: "Kimi K2 Thinking",
    capabilities: ["chat", "function_calling"],
    maxTokens: 262144,
    status: "stable",
  },
  {
    id: "@moonshot/kimi-k2-thinking-turbo" as AllModels,
    provider: "moonshot" as Provider,
    model: "kimi-k2-thinking-turbo",
    displayName: "Kimi K2 Thinking Turbo",
    capabilities: ["chat", "function_calling"],
    maxTokens: 262144,
    status: "stable",
  },
  {
    id: "@moonshot/kimi-k2-turbo-preview" as AllModels,
    provider: "moonshot" as Provider,
    model: "kimi-k2-turbo-preview",
    displayName: "Kimi K2 Turbo",
    capabilities: ["chat", "function_calling"],
    maxTokens: 262144,
    status: "stable",
  },
  {
    id: "@moonshot/kimi-k2.5" as AllModels,
    provider: "moonshot" as Provider,
    model: "kimi-k2.5",
    displayName: "Kimi K2.5",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 262144,
    status: "stable",
  },
  {
    id: "@moonshot/moonshot-v1-128k" as AllModels,
    provider: "moonshot" as Provider,
    model: "moonshot-v1-128k",
    displayName: "Moonshot V1 128K",
    capabilities: ["chat", "function_calling"],
    maxTokens: 131072,
    status: "stable",
  },
  {
    id: "@moonshot/moonshot-v1-32k" as AllModels,
    provider: "moonshot" as Provider,
    model: "moonshot-v1-32k",
    displayName: "Moonshot V1 32K",
    capabilities: ["chat", "function_calling"],
    maxTokens: 32768,
    status: "stable",
  },
  {
    id: "@moonshot/moonshot-v1-8k" as AllModels,
    provider: "moonshot" as Provider,
    model: "moonshot-v1-8k",
    displayName: "Moonshot V1 8K",
    capabilities: ["chat", "function_calling"],
    maxTokens: 8192,
    status: "stable",
  },
  {
    id: "@openai/chatgpt-4o-latest" as AllModels,
    provider: "openai" as Provider,
    model: "chatgpt-4o-latest",
    displayName: "Chatgpt 4o Latest",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/chatgpt-image-latest" as AllModels,
    provider: "openai" as Provider,
    model: "chatgpt-image-latest",
    displayName: "Chatgpt Image Latest",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-3.5-turbo" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-3.5-turbo",
    displayName: "GPT-3.5 Turbo",
    capabilities: ["chat", "function_calling"],
    maxTokens: 16385,
    status: "stable",
  },
  {
    id: "@openai/gpt-3.5-turbo-16k" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-3.5-turbo-16k",
    displayName: "GPT-3.5 Turbo 16K",
    capabilities: ["chat", "function_calling"],
    maxTokens: 16385,
    status: "stable",
  },
  {
    id: "@openai/gpt-3.5-turbo-instruct" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-3.5-turbo-instruct",
    displayName: "GPT-3.5 Turbo Instruct",
    capabilities: ["chat"],
    maxTokens: 16385,
    status: "stable",
  },
  {
    id: "@openai/gpt-4" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4",
    displayName: "GPT-4",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4-turbo" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4-turbo",
    displayName: "GPT-4 Turbo",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4-turbo-2024-04-09" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4-turbo-2024-04-09",
    displayName: "GPT 4 Turbo 2024 04 09",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4-turbo-preview" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4-turbo-preview",
    displayName: "Gpt 4 Turbo Preview",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4.1" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4.1",
    displayName: "GPT-4.1",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4.1-2025-04-14" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4.1-2025-04-14",
    displayName: "GPT 4.1 2025 04 14",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4.1-mini" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4.1-mini",
    displayName: "GPT-4.1 Mini",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4.1-mini-2025-04-14" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4.1-mini-2025-04-14",
    displayName: "GPT 4.1 Mini 2025 04 14",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4.1-nano" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4.1-nano",
    displayName: "GPT-4.1 Nano",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4.1-nano-2025-04-14" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4.1-nano-2025-04-14",
    displayName: "GPT 4.1 Nano 2025 04 14",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o",
    displayName: "GPT-4o",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-2024-05-13" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-2024-05-13",
    displayName: "GPT 4o 2024 05 13",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-2024-08-06" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-2024-08-06",
    displayName: "GPT 4o 2024 08 06",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-2024-11-20" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-2024-11-20",
    displayName: "GPT 4o 2024 11 20",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-audio-preview" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-audio-preview",
    displayName: "Gpt 4o Audio Preview",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-audio-preview-2024-12-17" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-audio-preview-2024-12-17",
    displayName: "GPT 4o Audio Preview 2024 12 17",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-audio-preview-2025-06-03" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-audio-preview-2025-06-03",
    displayName: "GPT 4o Audio Preview 2025 06 03",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-mini" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-mini",
    displayName: "GPT-4o Mini",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-mini-2024-07-18" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-mini-2024-07-18",
    displayName: "GPT 4o Mini 2024 07 18",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-mini-audio-preview" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-mini-audio-preview",
    displayName: "Gpt 4o Mini Audio Preview",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-mini-audio-preview-2024-12-17" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-mini-audio-preview-2024-12-17",
    displayName: "GPT 4o Mini Audio Preview 2024 12 17",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-mini-realtime-preview" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-mini-realtime-preview",
    displayName: "Gpt 4o Mini Realtime Preview",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-mini-realtime-preview-2024-12-17" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-mini-realtime-preview-2024-12-17",
    displayName: "GPT 4o Mini Realtime Preview 2024 12 17",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-mini-search-preview" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-mini-search-preview",
    displayName: "Gpt 4o Mini Search Preview",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-mini-search-preview-2025-03-11" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-mini-search-preview-2025-03-11",
    displayName: "GPT 4o Mini Search Preview 2025 03 11",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-mini-transcribe" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-mini-transcribe",
    displayName: "Gpt 4o Mini Transcribe",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-mini-transcribe-2025-03-20" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-mini-transcribe-2025-03-20",
    displayName: "GPT 4o Mini Transcribe 2025 03 20",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-mini-transcribe-2025-12-15" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-mini-transcribe-2025-12-15",
    displayName: "GPT 4o Mini Transcribe 2025 12 15",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-mini-tts" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-mini-tts",
    displayName: "Gpt 4o Mini Tts",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-mini-tts-2025-03-20" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-mini-tts-2025-03-20",
    displayName: "GPT 4o Mini Tts 2025 03 20",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-mini-tts-2025-12-15" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-mini-tts-2025-12-15",
    displayName: "GPT 4o Mini Tts 2025 12 15",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-realtime-preview" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-realtime-preview",
    displayName: "Gpt 4o Realtime Preview",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-realtime-preview-2024-12-17" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-realtime-preview-2024-12-17",
    displayName: "GPT 4o Realtime Preview 2024 12 17",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-realtime-preview-2025-06-03" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-realtime-preview-2025-06-03",
    displayName: "GPT 4o Realtime Preview 2025 06 03",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-search-preview" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-search-preview",
    displayName: "Gpt 4o Search Preview",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-search-preview-2025-03-11" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-search-preview-2025-03-11",
    displayName: "GPT 4o Search Preview 2025 03 11",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-transcribe" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-transcribe",
    displayName: "Gpt 4o Transcribe",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-4o-transcribe-diarize" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o-transcribe-diarize",
    displayName: "Gpt 4o Transcribe Diarize",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5",
    displayName: "GPT-5",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5-2025-08-07" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5-2025-08-07",
    displayName: "GPT 5 2025 08 07",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5-chat-latest" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5-chat-latest",
    displayName: "Gpt 5 Chat Latest",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5-codex" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5-codex",
    displayName: "GPT-5 Codex",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5-mini" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5-mini",
    displayName: "GPT-5 Mini",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5-mini-2025-08-07" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5-mini-2025-08-07",
    displayName: "GPT 5 Mini 2025 08 07",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5-nano" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5-nano",
    displayName: "GPT-5 Nano",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5-nano-2025-08-07" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5-nano-2025-08-07",
    displayName: "GPT 5 Nano 2025 08 07",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5-pro" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5-pro",
    displayName: "GPT-5 Pro",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5-pro-2025-10-06" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5-pro-2025-10-06",
    displayName: "GPT 5 Pro 2025 10 06",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5-search-api" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5-search-api",
    displayName: "Gpt 5 Search Api",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5-search-api-2025-10-14" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5-search-api-2025-10-14",
    displayName: "GPT 5 Search Api 2025 10 14",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5.1" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5.1",
    displayName: "GPT-5.1",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5.1-2025-11-13" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5.1-2025-11-13",
    displayName: "GPT 5.1 2025 11 13",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5.1-chat-latest" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5.1-chat-latest",
    displayName: "Gpt 5.1 Chat Latest",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5.1-codex" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5.1-codex",
    displayName: "GPT-5.1 Codex",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5.1-codex-max" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5.1-codex-max",
    displayName: "GPT-5.1 Codex Max",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5.1-codex-mini" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5.1-codex-mini",
    displayName: "GPT-5.1 Codex Mini",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5.2" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5.2",
    displayName: "GPT-5.2",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5.2-2025-12-11" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5.2-2025-12-11",
    displayName: "GPT 5.2 2025 12 11",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5.2-chat-latest" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5.2-chat-latest",
    displayName: "Gpt 5.2 Chat Latest",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5.2-codex" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5.2-codex",
    displayName: "GPT-5.2 Codex",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5.2-pro" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5.2-pro",
    displayName: "GPT-5.2 Pro",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5.2-pro-2025-12-11" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5.2-pro-2025-12-11",
    displayName: "GPT 5.2 Pro 2025 12 11",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5.3-codex" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5.3-codex",
    displayName: "GPT-5.3 Codex",
    capabilities: ["chat", "completions", "function_calling", "vision", "reasoning"],
    maxTokens: 400000,
    status: "stable",
  },
  {
    id: "@openai/gpt-5.3-codex-spark" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5.3-codex-spark",
    displayName: "GPT-5.3 Codex Spark",
    capabilities: ["chat", "completions", "function_calling", "vision", "reasoning"],
    maxTokens: 400000,
    status: "preview",
  },
  {
    id: "@openai/gpt-audio" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-audio",
    displayName: "Gpt Audio",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-audio-2025-08-28" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-audio-2025-08-28",
    displayName: "GPT Audio 2025 08 28",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-audio-mini" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-audio-mini",
    displayName: "Gpt Audio Mini",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-audio-mini-2025-10-06" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-audio-mini-2025-10-06",
    displayName: "GPT Audio Mini 2025 10 06",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-audio-mini-2025-12-15" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-audio-mini-2025-12-15",
    displayName: "GPT Audio Mini 2025 12 15",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-image-1" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-image-1",
    displayName: "Gpt Image 1",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-image-1-mini" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-image-1-mini",
    displayName: "Gpt Image 1 Mini",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-image-1.5" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-image-1.5",
    displayName: "Gpt Image 1.5",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-realtime" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-realtime",
    displayName: "Gpt Realtime",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-realtime-2025-08-28" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-realtime-2025-08-28",
    displayName: "GPT Realtime 2025 08 28",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-realtime-mini" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-realtime-mini",
    displayName: "Gpt Realtime Mini",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-realtime-mini-2025-10-06" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-realtime-mini-2025-10-06",
    displayName: "GPT Realtime Mini 2025 10 06",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/gpt-realtime-mini-2025-12-15" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-realtime-mini-2025-12-15",
    displayName: "GPT Realtime Mini 2025 12 15",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/o1" as AllModels,
    provider: "openai" as Provider,
    model: "o1",
    displayName: "O1",
    capabilities: ["chat", "function_calling"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@openai/o1-2024-12-17" as AllModels,
    provider: "openai" as Provider,
    model: "o1-2024-12-17",
    displayName: "O1 2024 12 17",
    capabilities: ["chat", "function_calling"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@openai/o1-pro" as AllModels,
    provider: "openai" as Provider,
    model: "o1-pro",
    displayName: "O1 Pro",
    capabilities: ["chat", "function_calling"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@openai/o1-pro-2025-03-19" as AllModels,
    provider: "openai" as Provider,
    model: "o1-pro-2025-03-19",
    displayName: "O1 Pro 2025 03 19",
    capabilities: ["chat", "function_calling"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@openai/o3" as AllModels,
    provider: "openai" as Provider,
    model: "o3",
    displayName: "O3",
    capabilities: ["chat", "function_calling"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@openai/o3-2025-04-16" as AllModels,
    provider: "openai" as Provider,
    model: "o3-2025-04-16",
    displayName: "O3 2025 04 16",
    capabilities: ["chat", "function_calling"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@openai/o3-mini" as AllModels,
    provider: "openai" as Provider,
    model: "o3-mini",
    displayName: "O3 Mini",
    capabilities: ["chat", "function_calling"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@openai/o3-mini-2025-01-31" as AllModels,
    provider: "openai" as Provider,
    model: "o3-mini-2025-01-31",
    displayName: "O3 Mini 2025 01 31",
    capabilities: ["chat", "function_calling"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@openai/o4-mini" as AllModels,
    provider: "openai" as Provider,
    model: "o4-mini",
    displayName: "O4 Mini",
    capabilities: ["chat", "function_calling"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@openai/o4-mini-2025-04-16" as AllModels,
    provider: "openai" as Provider,
    model: "o4-mini-2025-04-16",
    displayName: "O4 Mini 2025 04 16",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/o4-mini-deep-research" as AllModels,
    provider: "openai" as Provider,
    model: "o4-mini-deep-research",
    displayName: "O4 Mini Deep Research",
    capabilities: ["chat", "function_calling"],
    maxTokens: 200000,
    status: "stable",
  },
  {
    id: "@openai/o4-mini-deep-research-2025-06-26" as AllModels,
    provider: "openai" as Provider,
    model: "o4-mini-deep-research-2025-06-26",
    displayName: "O4 Mini Deep Research 2025 06 26",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/omni-moderation-2024-09-26" as AllModels,
    provider: "openai" as Provider,
    model: "omni-moderation-2024-09-26",
    displayName: "Omni Moderation 2024 09 26",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/omni-moderation-latest" as AllModels,
    provider: "openai" as Provider,
    model: "omni-moderation-latest",
    displayName: "Omni Moderation Latest",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/sora-2" as AllModels,
    provider: "openai" as Provider,
    model: "sora-2",
    displayName: "Sora 2",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/sora-2-pro" as AllModels,
    provider: "openai" as Provider,
    model: "sora-2-pro",
    displayName: "Sora 2 Pro",
    capabilities: ["chat", "function_calling"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openai/text-embedding-3-large" as AllModels,
    provider: "openai" as Provider,
    model: "text-embedding-3-large",
    displayName: "Text Embedding 3 Large",
    capabilities: ["embeddings"],
    maxTokens: 8191,
    status: "stable",
  },
  {
    id: "@openai/text-embedding-3-small" as AllModels,
    provider: "openai" as Provider,
    model: "text-embedding-3-small",
    displayName: "Text Embedding 3 Small",
    capabilities: ["embeddings"],
    maxTokens: 8191,
    status: "stable",
  },
  {
    id: "@openai/text-embedding-ada-002" as AllModels,
    provider: "openai" as Provider,
    model: "text-embedding-ada-002",
    displayName: "Text Embedding Ada 002",
    capabilities: ["embeddings"],
    maxTokens: 8191,
    status: "stable",
  },
  {
    id: "@openrouter/openai/gpt-3.5-turbo" as AllModels,
    provider: "openrouter" as Provider,
    model: "openai/gpt-3.5-turbo",
    displayName: "GPT-3.5 Turbo",
    capabilities: ["chat", "function_calling"],
    maxTokens: 16385,
    status: "stable",
  },
  {
    id: "@openrouter/openai/gpt-4" as AllModels,
    provider: "openrouter" as Provider,
    model: "openai/gpt-4",
    displayName: "GPT-4",
    capabilities: ["chat", "function_calling"],
    maxTokens: 8192,
    status: "stable",
  },
  {
    id: "@openrouter/openai/gpt-4-turbo" as AllModels,
    provider: "openrouter" as Provider,
    model: "openai/gpt-4-turbo",
    displayName: "GPT-4 Turbo",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openrouter/openai/gpt-4o" as AllModels,
    provider: "openrouter" as Provider,
    model: "openai/gpt-4o",
    displayName: "GPT-4o",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openrouter/openai/gpt-4o-mini" as AllModels,
    provider: "openrouter" as Provider,
    model: "openai/gpt-4o-mini",
    displayName: "GPT-4o Mini",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 128000,
    status: "stable",
  },
  {
    id: "@openrouter/openai/text-embedding-ada-002" as AllModels,
    provider: "openrouter" as Provider,
    model: "openai/text-embedding-ada-002",
    displayName: "Text Embedding Ada 002",
    capabilities: ["embeddings"],
    maxTokens: 8191,
    status: "stable",
  },
  {
    id: "@qwen/qwen-vl-max" as AllModels,
    provider: "qwen" as Provider,
    model: "qwen-vl-max",
    displayName: "Qwen VL Max",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 131072,
    status: "stable",
  },
  {
    id: "@qwen/qwen-vl-plus" as AllModels,
    provider: "qwen" as Provider,
    model: "qwen-vl-plus",
    displayName: "Qwen VL Plus",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 131072,
    status: "stable",
  },
  {
    id: "@qwen/qwen2.5-72b-instruct" as AllModels,
    provider: "qwen" as Provider,
    model: "qwen2.5-72b-instruct",
    displayName: "Qwen2.5 72B Instruct",
    capabilities: ["chat", "function_calling"],
    maxTokens: 131072,
    status: "stable",
  },
  {
    id: "@qwen/qwen3-14b" as AllModels,
    provider: "qwen" as Provider,
    model: "qwen3-14b",
    displayName: "Qwen3 14B",
    capabilities: ["chat", "function_calling"],
    maxTokens: 131072,
    status: "stable",
  },
  {
    id: "@qwen/qwen3-235b-a22b" as AllModels,
    provider: "qwen" as Provider,
    model: "qwen3-235b-a22b",
    displayName: "Qwen3 235B A22B",
    capabilities: ["chat", "function_calling"],
    maxTokens: 131072,
    status: "stable",
  },
  {
    id: "@qwen/qwen3-32b" as AllModels,
    provider: "qwen" as Provider,
    model: "qwen3-32b",
    displayName: "Qwen3 32B",
    capabilities: ["chat", "function_calling"],
    maxTokens: 131072,
    status: "stable",
  },
  {
    id: "@qwen/qwen3-8b" as AllModels,
    provider: "qwen" as Provider,
    model: "qwen3-8b",
    displayName: "Qwen3 8B",
    capabilities: ["chat", "function_calling"],
    maxTokens: 131072,
    status: "stable",
  },
  {
    id: "@qwen/qwen3-max" as AllModels,
    provider: "qwen" as Provider,
    model: "qwen3-max",
    displayName: "Qwen3 Max",
    capabilities: ["chat", "function_calling"],
    maxTokens: 262144,
    status: "stable",
  },
  {
    id: "@qwen/qwen3-tts-flash" as AllModels,
    provider: "qwen" as Provider,
    model: "qwen3-tts-flash",
    displayName: "Qwen3 TTS Flash",
    capabilities: ["audio"],
    maxTokens: 4096,
    status: "stable",
  },
  {
    id: "@qwen/qwen3-tts-instruct-flash" as AllModels,
    provider: "qwen" as Provider,
    model: "qwen3-tts-instruct-flash",
    displayName: "Qwen3 TTS Instruct Flash",
    capabilities: ["audio"],
    maxTokens: 4096,
    status: "stable",
  },
  {
    id: "@qwen/qwen3-tts-vc" as AllModels,
    provider: "qwen" as Provider,
    model: "qwen3-tts-vc",
    displayName: "Qwen3 TTS Voice Clone",
    capabilities: ["audio"],
    maxTokens: 4096,
    status: "stable",
  },
  {
    id: "@qwen/qwen3-tts-vd" as AllModels,
    provider: "qwen" as Provider,
    model: "qwen3-tts-vd",
    displayName: "Qwen3 TTS Voice Design",
    capabilities: ["audio"],
    maxTokens: 4096,
    status: "stable",
  },
  {
    id: "@qwen/qwen3.5-flash" as AllModels,
    provider: "qwen" as Provider,
    model: "qwen3.5-flash",
    displayName: "Qwen3.5 Flash",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 1000000,
    status: "stable",
  },
  {
    id: "@qwen/qwen3.5-plus" as AllModels,
    provider: "qwen" as Provider,
    model: "qwen3.5-plus",
    displayName: "Qwen3.5 Plus",
    capabilities: ["chat", "function_calling", "vision"],
    maxTokens: 1000000,
    status: "stable",
  },
  {
    id: "@qwen/qwq-plus" as AllModels,
    provider: "qwen" as Provider,
    model: "qwq-plus",
    displayName: "QwQ Plus",
    capabilities: ["chat", "function_calling"],
    maxTokens: 131072,
    status: "stable",
  },
  {
    id: "@qwen/text-embedding-v3" as AllModels,
    provider: "qwen" as Provider,
    model: "text-embedding-v3",
    displayName: "Qwen Text Embedding V3",
    capabilities: ["embeddings"],
    maxTokens: 8192,
    status: "stable",
  },
] as const;

/**
 * Get metadata for a specific model
 */
export function getModelMetadata(modelId: AllModels): ModelMetadata | undefined {
  return modelMetadata.find((m) => m.id === modelId);
}

/**
 * Get all models for a specific provider
 */
export function getModelsByProvider(provider: Provider): readonly ModelMetadata[] {
  return modelMetadata.filter((m) => m.provider === provider);
}

/**
 * Check if a string is a valid model identifier
 */
export function isValidModel(modelId: string): modelId is AllModels {
  return allModels.includes(modelId as AllModels);
}

/**
 * Parse a model identifier into provider and model name
 */
export function parseModelId(modelId: AllModels): { provider: Provider; model: string } {
  const match = modelId.match(/^@([^/]+)\/(.+)$/);
  if (!match || !match[1] || !match[2]) throw new Error(`Invalid model ID format: ${modelId}`);
  return { provider: match[1] as Provider, model: match[2] };
}
