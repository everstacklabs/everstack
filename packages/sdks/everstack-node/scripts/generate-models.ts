#!/usr/bin/env tsx
/// <reference types="node" />
/**
 * Model Type Generator
 *
 * Reads the model catalog from data/catalog/models.yaml and generates
 * TypeScript types for type-safe model autocomplete in the SDK.
 *
 * Usage: pnpm generate:models
 */

import * as fs from "fs";
import * as path from "path";
import { fileURLToPath } from "url";
import { parse } from "yaml";

// Get directory name in ESM
const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);

// Paths relative to package root
const CATALOG_PATH = path.resolve(
    __dirname,
    "../../../../data/catalog/models.yaml"
);
const OUTPUT_PATH = path.resolve(
    __dirname,
    "../src/generated/models.ts"
);

type Capability =
    | "chat"
    | "embeddings"
    | "function_calling"
    | "vision"
    | "extended_thinking"
    | "computer_use"
    | "reasoning"
    | "rerank"
    | "completions"
    | "audio"
    | "coding"
    | "deep_research"
    | "search";

const CAPABILITY_TYPE =
    '"chat" | "embeddings" | "function_calling" | "vision" | "extended_thinking" | "computer_use" | "reasoning" | "rerank" | "completions" | "audio" | "coding" | "deep_research" | "search"';

interface ModelEntry {
    name: string;
    display_name: string;
    capabilities: Capability[];
    max_tokens: number;
    input_cost_per_1k: number;
    output_cost_per_1k: number;
    status: "stable" | "deprecated" | "experimental" | "preview";
}

interface ProviderEntry {
    name: string;
    base_url: string;
    models: ModelEntry[];
}

interface Catalog {
    providers: Record<string, ProviderEntry>;
}

function toTitleCase(str: string): string {
    return str
        .split(/[-_]/)
        .map((word) => word.charAt(0).toUpperCase() + word.slice(1).toLowerCase())
        .join("");
}

function generateModelsFile(catalog: Catalog): string {
    const lines: string[] = [
        "// AUTO-GENERATED FILE - DO NOT EDIT DIRECTLY",
        "// Generated from data/catalog/models.yaml",
        `// Last generated: ${new Date().toISOString()}`,
        "",
        "/* eslint-disable */",
        "",
    ];

    const providerTypes: string[] = [];
    const allModelStrings: string[] = [];
    const modelMetadata: Array<{
        id: string;
        provider: string;
        model: string;
        displayName: string;
        capabilities: Capability[];
        maxTokens: number;
        status: string;
    }> = [];

    // Sort providers alphabetically for consistent output
    const sortedProviders = Object.entries(catalog.providers).sort(([a], [b]) =>
        a.localeCompare(b)
    );

    for (const [providerId, provider] of sortedProviders) {
        // Skip providers with no models
        if (!provider.models || provider.models.length === 0) {
            continue;
        }

        const typeName = `${toTitleCase(providerId)}Model`;
        const modelLiterals: string[] = [];

        // Filter to only stable models and sort by name
        const stableModels = provider.models
            .filter((m) => m.status !== "deprecated")
            .sort((a, b) => a.name.localeCompare(b.name));

        for (const model of stableModels) {
            const fullModelId = `@${providerId}/${model.name}`;
            modelLiterals.push(`  | "${fullModelId}"`);
            allModelStrings.push(fullModelId);

            modelMetadata.push({
                id: fullModelId,
                provider: providerId,
                model: model.name,
                displayName: model.display_name,
                capabilities: model.capabilities,
                maxTokens: model.max_tokens,
                status: model.status,
            });
        }

        if (modelLiterals.length > 0) {
            lines.push(`/**`);
            lines.push(` * ${provider.name} models`);
            lines.push(` */`);
            lines.push(`export type ${typeName} =`);
            lines.push(modelLiterals.join("\n") + ";");
            lines.push("");
            providerTypes.push(typeName);
        }
    }

    // Generate combined AllModels type
    lines.push("/**");
    lines.push(" * Union of all available models across all providers");
    lines.push(" */");
    if (providerTypes.length > 0) {
        lines.push(`export type AllModels =`);
        lines.push(providerTypes.map((t) => `  | ${t}`).join("\n") + ";");
    } else {
        lines.push("export type AllModels = string;");
    }
    lines.push("");

    // Generate provider list
    lines.push("/**");
    lines.push(" * List of all provider identifiers");
    lines.push(" */");
    lines.push(`export const providers = [`);
    for (const [providerId, provider] of sortedProviders) {
        if (provider.models && provider.models.length > 0) {
            lines.push(`  "${providerId}",`);
        }
    }
    lines.push(`] as const;`);
    lines.push("");
    lines.push("export type Provider = (typeof providers)[number];");
    lines.push("");

    // Generate const array of all models
    lines.push("/**");
    lines.push(" * Array of all available model identifiers");
    lines.push(" */");
    lines.push(`export const allModels: readonly AllModels[] = [`);
    for (const modelId of allModelStrings.sort()) {
        lines.push(`  "${modelId}",`);
    }
    lines.push(`] as const;`);
    lines.push("");

    // Generate model metadata interface and array
    lines.push("/**");
    lines.push(" * Metadata for a model");
    lines.push(" */");
    lines.push("export interface ModelMetadata {");
    lines.push("  /** Full model identifier in @provider/model format */");
    lines.push("  id: AllModels;");
    lines.push("  /** Provider identifier */");
    lines.push("  provider: Provider;");
    lines.push("  /** Model name (without provider prefix) */");
    lines.push("  model: string;");
    lines.push("  /** Human-readable display name */");
    lines.push("  displayName: string;");
    lines.push("  /** Model capabilities */");
    lines.push(`  capabilities: readonly (${CAPABILITY_TYPE})[];`);
    lines.push("  /** Maximum context window in tokens */");
    lines.push("  maxTokens: number;");
    lines.push("  /** Model status */");
    lines.push('  status: "stable" | "experimental" | "preview";');
    lines.push("}");
    lines.push("");

    // Generate metadata array
    lines.push("/**");
    lines.push(" * Metadata for all available models");
    lines.push(" */");
    lines.push("export const modelMetadata: readonly ModelMetadata[] = [");
    for (const meta of modelMetadata.sort((a, b) => a.id.localeCompare(b.id))) {
        lines.push("  {");
        lines.push(`    id: "${meta.id}" as AllModels,`);
        lines.push(`    provider: "${meta.provider}" as Provider,`);
        lines.push(`    model: "${meta.model}",`);
        lines.push(`    displayName: "${meta.displayName}",`);
        lines.push(
            `    capabilities: [${meta.capabilities.map((c) => `"${c}"`).join(", ")}],`
        );
        lines.push(`    maxTokens: ${meta.maxTokens},`);
        lines.push(`    status: "${meta.status}",`);
        lines.push("  },");
    }
    lines.push("] as const;");
    lines.push("");

    // Helper functions
    lines.push("/**");
    lines.push(" * Get metadata for a specific model");
    lines.push(" */");
    lines.push(
        "export function getModelMetadata(modelId: AllModels): ModelMetadata | undefined {"
    );
    lines.push("  return modelMetadata.find((m) => m.id === modelId);");
    lines.push("}");
    lines.push("");

    lines.push("/**");
    lines.push(" * Get all models for a specific provider");
    lines.push(" */");
    lines.push(
        "export function getModelsByProvider(provider: Provider): readonly ModelMetadata[] {"
    );
    lines.push("  return modelMetadata.filter((m) => m.provider === provider);");
    lines.push("}");
    lines.push("");

    lines.push("/**");
    lines.push(" * Check if a string is a valid model identifier");
    lines.push(" */");
    lines.push("export function isValidModel(modelId: string): modelId is AllModels {");
    lines.push("  return allModels.includes(modelId as AllModels);");
    lines.push("}");
    lines.push("");

    lines.push("/**");
    lines.push(" * Parse a model identifier into provider and model name");
    lines.push(" */");
    lines.push(
        "export function parseModelId(modelId: AllModels): { provider: Provider; model: string } {"
    );
    lines.push('  const match = modelId.match(/^@([^/]+)\\/(.+)$/);');
    lines.push('  if (!match || !match[1] || !match[2]) throw new Error(`Invalid model ID format: ${modelId}`);');
    lines.push("  return { provider: match[1] as Provider, model: match[2] };");
    lines.push("}");
    lines.push("");

    return lines.join("\n");
}

async function main() {
    console.log("Reading catalog from:", CATALOG_PATH);

    if (!fs.existsSync(CATALOG_PATH)) {
        console.error("Catalog file not found:", CATALOG_PATH);
        process.exit(1);
    }

    const catalogContent = fs.readFileSync(CATALOG_PATH, "utf-8");
    const catalog = parse(catalogContent) as Catalog;

    console.log(
        "Found providers:",
        Object.keys(catalog.providers).join(", ")
    );

    const output = generateModelsFile(catalog);

    // Ensure output directory exists
    const outputDir = path.dirname(OUTPUT_PATH);
    if (!fs.existsSync(outputDir)) {
        fs.mkdirSync(outputDir, { recursive: true });
    }

    fs.writeFileSync(OUTPUT_PATH, output);
    console.log("Generated:", OUTPUT_PATH);

    // Count models
    let totalModels = 0;
    for (const provider of Object.values(catalog.providers)) {
        totalModels += provider.models?.filter((m) => m.status !== "deprecated").length ?? 0;
    }
    console.log(`Total models: ${totalModels}`);
}

main().catch((err) => {
    console.error("Error:", err);
    process.exit(1);
});
