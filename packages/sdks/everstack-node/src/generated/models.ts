// AUTO-GENERATED FILE - DO NOT EDIT DIRECTLY
// Generated from data/catalog/models.yaml
// Last generated: 2026-01-07T01:20:15.311Z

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
  | "@anthropic/claude-opus-4-0-20250514"
  | "@anthropic/claude-opus-4-1-20250805"
  | "@anthropic/claude-opus-4-latest"
  | "@anthropic/claude-sonnet-4-20250514"
  | "@anthropic/claude-sonnet-4-latest";

/**
 * Cohere models
 */
export type CohereModel =
  | "@cohere/command-a-03-2025"
  | "@cohere/command-a-reasoning-08-2025"
  | "@cohere/command-light"
  | "@cohere/embed-english-v3.0"
  | "@cohere/embed-multilingual-v3.0";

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
 * Mistral AI models
 */
export type MistralModel =
  | "@mistral/magistral-small-2509"
  | "@mistral/voxtral-small-2507";

/**
 * OpenAI models
 */
export type OpenaiModel =
  | "@openai/gpt-3.5-turbo"
  | "@openai/gpt-4"
  | "@openai/gpt-4-turbo"
  | "@openai/gpt-4o"
  | "@openai/gpt-4o-mini"
  | "@openai/gpt-5-nano"
  | "@openai/gpt-5.1"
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
 * Union of all available models across all providers
 */
export type AllModels =
  | AnthropicModel
  | CohereModel
  | GoogleModel
  | HuggingfaceModel
  | MistralModel
  | OpenaiModel
  | OpenrouterModel;

/**
 * List of all provider identifiers
 */
export const providers = [
  "anthropic",
  "cohere",
  "google",
  "huggingface",
  "mistral",
  "openai",
  "openrouter",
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
  "@anthropic/claude-opus-4-0-20250514",
  "@anthropic/claude-opus-4-1-20250805",
  "@anthropic/claude-opus-4-latest",
  "@anthropic/claude-sonnet-4-20250514",
  "@anthropic/claude-sonnet-4-latest",
  "@cohere/command-a-03-2025",
  "@cohere/command-a-reasoning-08-2025",
  "@cohere/command-light",
  "@cohere/embed-english-v3.0",
  "@cohere/embed-multilingual-v3.0",
  "@google/gemini-1.5-flash",
  "@google/gemini-1.5-pro",
  "@google/gemini-pro",
  "@huggingface/huggingface/gpt-3.5-turbo",
  "@huggingface/huggingface/gpt-4",
  "@huggingface/huggingface/gpt-4-turbo",
  "@huggingface/huggingface/gpt-4o",
  "@huggingface/huggingface/gpt-4o-mini",
  "@huggingface/huggingface/text-embedding-ada-002",
  "@mistral/magistral-small-2509",
  "@mistral/voxtral-small-2507",
  "@openai/gpt-3.5-turbo",
  "@openai/gpt-4",
  "@openai/gpt-4-turbo",
  "@openai/gpt-4o",
  "@openai/gpt-4o-mini",
  "@openai/gpt-5-nano",
  "@openai/gpt-5.1",
  "@openai/text-embedding-3-large",
  "@openai/text-embedding-3-small",
  "@openai/text-embedding-ada-002",
  "@openrouter/openai/gpt-3.5-turbo",
  "@openrouter/openai/gpt-4",
  "@openrouter/openai/gpt-4-turbo",
  "@openrouter/openai/gpt-4o",
  "@openrouter/openai/gpt-4o-mini",
  "@openrouter/openai/text-embedding-ada-002",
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
  capabilities: readonly ("chat" | "embeddings" | "function_calling" | "vision" | "extended_thinking" | "computer_use")[];
  /** Maximum context window in tokens */
  maxTokens: number;
  /** Model status */
  status: "stable" | "experimental";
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
    capabilities: ["chat", "function_calling", "vision"],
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
    displayName: "Command A 03-2025",
    capabilities: ["chat"],
    maxTokens: 4096,
    status: "stable",
  },
  {
    id: "@cohere/command-a-reasoning-08-2025" as AllModels,
    provider: "cohere" as Provider,
    model: "command-a-reasoning-08-2025",
    displayName: "Command A Reasoning 08-2025",
    capabilities: ["chat"],
    maxTokens: 4096,
    status: "stable",
  },
  {
    id: "@cohere/command-light" as AllModels,
    provider: "cohere" as Provider,
    model: "command-light",
    displayName: "Command Light",
    capabilities: ["chat"],
    maxTokens: 4096,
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
    id: "@cohere/embed-multilingual-v3.0" as AllModels,
    provider: "cohere" as Provider,
    model: "embed-multilingual-v3.0",
    displayName: "Embed Multilingual v3.0",
    capabilities: ["embeddings"],
    maxTokens: 512,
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
    id: "@openai/gpt-3.5-turbo" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-3.5-turbo",
    displayName: "GPT-3.5 Turbo",
    capabilities: ["chat", "function_calling"],
    maxTokens: 16385,
    status: "stable",
  },
  {
    id: "@openai/gpt-4" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4",
    displayName: "GPT-4",
    capabilities: ["chat", "function_calling"],
    maxTokens: 8192,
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
    id: "@openai/gpt-4o" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-4o",
    displayName: "GPT-4o",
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
    id: "@openai/gpt-5-nano" as AllModels,
    provider: "openai" as Provider,
    model: "gpt-5-nano",
    displayName: "GPT-5 Nano",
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
