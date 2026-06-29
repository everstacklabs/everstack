import { Route } from '@/routes/observability/traces'
import { getSpanDisplayConfig, humanizeSpanName } from '@/utils/span-title-name-map'
import { SpanTypeSummaryCard } from './span-type-summary-card'
import {
  categoryIcons,
  categoryColors,
  categoryLabels,
} from '@/utils/span-display-helpers'
import { extractTraceSummary } from '@/utils/trace-summary'
import { getAttr } from '@/utils/traces-common'
import {
  summarizeGuardrails,
  type GuardrailCheck,
  type RawSpanEvent,
} from '@/utils/guardrail-events'
import type {
  Span,
  Trace,
} from '@everstack/proto/everstack/traces/v1/traces_pb'
import { ui } from '@everstack/ui'
import { capitalize } from '@everstack/utils/functions/capitalize'
import { cn } from '@everstack/utils/functions/cn'
import dayjs from 'dayjs'
import {
  Activity,
  ArrowLeft,
  CheckCircle2,
  Clock,
  Code,
  Database,
  DollarSign,
  ExternalLink,
  Info,
  Layers,
  MessageSquare,
  Server,
  Shield,
  Sparkles,
  Target,
  Zap,
  AlertCircle,
  AlertTriangle,
  Play,
  ChevronRight,
  Search,
  XCircle,
  RotateCcw,
  ArrowRight,
  Gauge,
  Tag,
  Hash,
  Radio,
  GitCompare,
} from 'lucide-react'
import { useState } from 'react'
import { Link } from '@tanstack/react-router'

import { JsonViewer } from '@/ui/json-viewer'
import Markdown from 'react-markdown'
import { ProviderDisplay } from '../providers/provider-icon'
import {
  formatDuration,
  formatCost,
  formatTokens,
  parseTokenCount,
  safeJsonParse,
  calculatePercentage,
  safeBigIntToNumber,
} from '@/utils/trace-formatters'
import { AttributeDisplay } from './attribute-display'
import {
  AddToDatasetDialog,
  type AddToDatasetPayload,
} from '@/components/evaluations/add-to-dataset-dialog'
import type { JsonObject } from '@/server/datasets'
import { ScoresPanel } from './scores-panel'
import { AnnotationsPanel } from './annotations-panel'
import { TraceCostBreakdown } from './trace-cost-breakdown'
import {
  tokenTint,
  vizTrack,
  statusTint,
  statusBadge,
  roleBadge,
  costBadgeCls,
} from './trace-viz'
import { GenerationPlayback, isPlaybackable } from './generation-playback'
import { TokenHighlight, isTokenHighlightable } from './token-highlight'
import { ConversationView, hasStructuredConversation } from './conversation-view'
import { AgentRunSummary } from './agent-run-summary'
import {
  groupAttributes as groupAttributesByPrefix,
  getGroupDescription,
  sortAttributeKeys,
} from '@/utils/attribute-formatter'

const {
  Badge,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  Button,
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
  TooltipProvider,
  Tooltip,
} = ui

interface TraceOverviewProps {
  trace: Trace
  selectedSpan?: Span
  allSpans?: Span[]
}

// --- Formatters ---

function timestampToMs(timestamp: any): number {
  if (!timestamp) return 0
  if (timestamp.seconds !== undefined) {
    const seconds =
      typeof timestamp.seconds === 'bigint'
        ? safeBigIntToNumber(timestamp.seconds)
        : Number(timestamp.seconds || 0)
    const nanos =
      typeof timestamp.nanos === 'bigint'
        ? safeBigIntToNumber(timestamp.nanos)
        : Number(timestamp.nanos || 0)
    return seconds * 1000 + nanos / 1_000_000
  }
  // Fallback for other timestamp formats
  if (timestamp instanceof Date) {
    return timestamp.getTime()
  }
  if (typeof timestamp === 'number') {
    return timestamp
  }
  return new Date(timestamp).getTime()
}

function formatTimestamp(timestamp: any): string {
  if (!timestamp) return 'N/A'
  // Handle protobuf Timestamp with seconds property
  if (timestamp.seconds !== undefined) {
    const seconds =
      typeof timestamp.seconds === 'bigint'
        ? safeBigIntToNumber(timestamp.seconds)
        : Number(timestamp.seconds || 0)
    const date = new Date(seconds * 1000)
    return dayjs(date).format('MMM D, HH:mm:ss.SSS')
  }
  // Fallback for Date objects or other formats
  if (timestamp instanceof Date) {
    return dayjs(timestamp).format('MMM D, HH:mm:ss.SSS')
  }
  // Try to parse as date string or number
  return dayjs(timestamp).format('MMM D, HH:mm:ss.SSS')
}

function safeToString(value: any): string {
  if (value === null || value === undefined) return ''
  if (typeof value === 'string') return value
  if (typeof value === 'number' || typeof value === 'boolean')
    return String(value)
  if (typeof value === 'object') return JSON.stringify(value)
  return String(value)
}

// --- Components ---

/**
 * Plain, JSON-safe projection of a trace's spans for the raw "JSON" view.
 * Drops proto noise and coerces bigint timings to numbers. The JsonViewer
 * deep-parses any attribute values that are themselves JSON strings, so nested
 * payloads (messages, tool args, responses) render as a tree, not an escaped
 * string.
 */
function buildRawTrace(spans: Span[]): Record<string, unknown> {
  const num = (v: unknown) => (typeof v === 'bigint' ? Number(v) : v)
  return {
    traceId: spans[0]?.traceId,
    spanCount: spans.length,
    spans: spans.map((s) => ({
      spanId: s.spanId,
      parentSpanId: s.parentSpanId || undefined,
      name: s.spanName,
      kind: s.spanKind,
      status: s.statusCode,
      statusMessage: s.statusMessage || undefined,
      duration: num(s.duration),
      attributes: s.spanAttributes,
      resourceAttributes: s.resourceAttributes,
    })),
  }
}

// Shared legend row for the token breakdown bars: swatch · label · value · pct.
function TokenLegend({
  tint,
  label,
  value,
  pct,
}: {
  tint: { dot: string; text: string }
  label: string
  value: string
  pct?: string
}) {
  return (
    <div className="flex items-center gap-2">
      <span className={cn('w-2.5 h-2.5 rounded-sm shrink-0', tint.dot)} />
      <span className="text-zinc-400">{label}:</span>
      <span className={cn('font-mono', tint.text)}>{value}</span>
      {pct && <span className="text-zinc-500">({pct})</span>}
    </div>
  )
}

// Token breakdown visualization component
function TokenBreakdownSection({
  spans,
  inputTokens,
  outputTokens,
}: {
  spans: Span[]
  inputTokens: number
  outputTokens: number
}) {
  // Use the aggregated token counts passed from parent (from summary)
  const totalInput = inputTokens
  const totalOutput = outputTokens
  const totalTokens = totalInput + totalOutput

  // Find the provider span for detailed breakdown data
  const providerSpan = spans.find(
    (span) =>
      span.spanName.startsWith('provider.') ||
      getAttr(span, 'observation.type') === 'GENERATION',
  )

  // Get token breakdown attributes from provider span
  const cachedTokens = providerSpan
    ? parseTokenCount(getAttr(providerSpan, 'llm.tokens.cached'))
    : 0
  const reasoningTokens = providerSpan
    ? parseTokenCount(getAttr(providerSpan, 'llm.tokens.reasoning'))
    : 0
  const audioTokens = providerSpan
    ? parseTokenCount(getAttr(providerSpan, 'llm.tokens.audio'))
    : 0
  const textTokens = providerSpan
    ? parseTokenCount(getAttr(providerSpan, 'llm.tokens.text'))
    : 0

  // Get detailed breakdown JSON
  const promptDetailsRaw = providerSpan
    ? getAttr(providerSpan, 'llm.tokens.prompt_details')
    : null
  const completionDetailsRaw = providerSpan
    ? getAttr(providerSpan, 'llm.tokens.completion_details')
    : null
  const perMessageTokensRaw = providerSpan
    ? getAttr(providerSpan, 'llm.tokens.per_message')
    : null

  // Parse JSON data
  const promptDetails = safeJsonParse<any>(promptDetailsRaw, null)
  const completionDetails = safeJsonParse<any>(completionDetailsRaw, null)
  const perMessageTokens = safeJsonParse<number[]>(perMessageTokensRaw, [])

  const hasDetailedBreakdown =
    cachedTokens > 0 ||
    reasoningTokens > 0 ||
    audioTokens > 0 ||
    textTokens > 0 ||
    promptDetails ||
    completionDetails ||
    perMessageTokens.length > 0

  // Get model info to show appropriate message
  const model = providerSpan
    ? getAttr(providerSpan, 'llm.response.model') ||
    getAttr(providerSpan, 'llm.request.model') ||
    ''
    : ''

  return (
    <div className="space-y-4">
      {/* Always show input/output distribution */}
      {totalTokens > 0 && (
        <div className="bg-brand-main-600/10 rounded-md p-4 border border-brand-main-500">
          <div className="flex items-center gap-2 mb-3">
            <Zap className="h-4 w-4 text-brand-main-400" />
            <span className="font-medium text-sm text-zinc-200">
              Token Distribution
            </span>
          </div>

          {/* Proportional bar — labels live in the legend so nothing overflows */}
          <div
            className={cn(
              'h-2.5 rounded-full overflow-hidden flex gap-px mb-3',
              vizTrack,
            )}
          >
            {cachedTokens > 0 && (
              <div
                className={cn('h-full', tokenTint.cached.bar)}
                style={{ width: `${(cachedTokens / totalTokens) * 100}%` }}
                title={`Cached: ${cachedTokens} tokens (charged at provider's cache rate)`}
              />
            )}
            <div
              className={cn('h-full', tokenTint.input.bar)}
              style={{
                width: `${((totalInput - cachedTokens) / totalTokens) * 100}%`,
              }}
              title={`${cachedTokens > 0 ? 'Fresh input' : 'Input'}: ${totalInput - cachedTokens} tokens`}
            />
            <div
              className={cn('h-full', tokenTint.output.bar)}
              style={{ width: `${(totalOutput / totalTokens) * 100}%` }}
              title={`Output: ${totalOutput} tokens`}
            />
          </div>

          <div
            className={`grid ${cachedTokens > 0 ? 'grid-cols-4' : 'grid-cols-3'} gap-3 text-xs`}
          >
            {cachedTokens > 0 && (
              <TokenLegend
                tint={tokenTint.cached}
                label="Cached"
                value={formatTokens(cachedTokens)}
                pct={calculatePercentage(cachedTokens, totalTokens, 0)}
              />
            )}
            <TokenLegend
              tint={tokenTint.input}
              label={cachedTokens > 0 ? 'Fresh' : 'Input'}
              value={formatTokens(totalInput - cachedTokens)}
              pct={calculatePercentage(totalInput - cachedTokens, totalTokens, 0)}
            />
            <TokenLegend
              tint={tokenTint.output}
              label="Output"
              value={formatTokens(totalOutput)}
              pct={calculatePercentage(totalOutput, totalTokens, 0)}
            />
            <div className="flex items-center gap-2">
              <span className="text-zinc-400">Ratio:</span>
              <span className="font-mono text-zinc-200">
                1:{(totalOutput / Math.max(totalInput, 1)).toFixed(2)}
              </span>
            </div>
          </div>
        </div>
      )}

      {/* Detailed breakdown section */}
      {hasDetailedBreakdown ? (
        <>
          {/* Prompt Token Breakdown */}
          {(cachedTokens > 0 || promptDetails) && (
            <div className="bg-brand-main-600/10 rounded-md p-4 border border-brand-main-500">
              <div className="flex items-center gap-2 mb-3">
                <Target className={cn('h-4 w-4', tokenTint.input.text)} />
                <span className="font-medium text-sm text-zinc-200">
                  Input Token Breakdown
                </span>
              </div>

              <div
                className={cn(
                  'h-2 rounded-full overflow-hidden flex gap-px mb-3',
                  vizTrack,
                )}
              >
                {cachedTokens > 0 && totalInput > 0 && (
                  <div
                    className={cn('h-full', tokenTint.cached.bar)}
                    style={{ width: `${(cachedTokens / totalInput) * 100}%` }}
                    title={`Cached: ${cachedTokens} tokens`}
                  />
                )}
                <div
                  className={cn('h-full flex-1', tokenTint.input.bar)}
                  title={`Computed: ${totalInput - cachedTokens} tokens`}
                />
              </div>

              <div className="grid grid-cols-2 gap-3 text-xs">
                {cachedTokens > 0 && (
                  <TokenLegend
                    tint={tokenTint.cached}
                    label="Cached"
                    value={formatTokens(cachedTokens)}
                    pct={calculatePercentage(cachedTokens, totalInput)}
                  />
                )}
                <TokenLegend
                  tint={tokenTint.input}
                  label="Computed"
                  value={formatTokens(totalInput - cachedTokens)}
                />
              </div>
            </div>
          )}

          {/* Completion Token Breakdown */}
          {(reasoningTokens > 0 || completionDetails) && (
            <div className="bg-brand-main-600/10 rounded-md p-4 border border-brand-main-500">
              <div className="flex items-center gap-2 mb-3">
                <Sparkles className={cn('h-4 w-4', tokenTint.reasoning.text)} />
                <span className="font-medium text-sm text-zinc-200">
                  Output Token Breakdown
                </span>
              </div>

              <div
                className={cn(
                  'h-2 rounded-full overflow-hidden flex gap-px mb-3',
                  vizTrack,
                )}
              >
                {reasoningTokens > 0 && totalOutput > 0 && (
                  <div
                    className={cn('h-full', tokenTint.reasoning.bar)}
                    style={{
                      width: `${(reasoningTokens / totalOutput) * 100}%`,
                    }}
                    title={`Reasoning: ${reasoningTokens} tokens`}
                  />
                )}
                {audioTokens > 0 && totalOutput > 0 && (
                  <div
                    className={cn('h-full', tokenTint.audio.bar)}
                    style={{ width: `${(audioTokens / totalOutput) * 100}%` }}
                    title={`Audio: ${audioTokens} tokens`}
                  />
                )}
                <div
                  className={cn('h-full flex-1', tokenTint.output.bar)}
                  title={`Text: ${totalOutput - reasoningTokens - audioTokens} tokens`}
                />
              </div>

              <div className="grid grid-cols-3 gap-3 text-xs">
                {reasoningTokens > 0 && (
                  <TokenLegend
                    tint={tokenTint.reasoning}
                    label="Reasoning"
                    value={formatTokens(reasoningTokens)}
                  />
                )}
                {audioTokens > 0 && (
                  <TokenLegend
                    tint={tokenTint.audio}
                    label="Audio"
                    value={formatTokens(audioTokens)}
                  />
                )}
                <TokenLegend
                  tint={tokenTint.output}
                  label="Text"
                  value={formatTokens(totalOutput - reasoningTokens - audioTokens)}
                />
              </div>
            </div>
          )}

          {/* Per-Message Token Breakdown */}
          {perMessageTokens.length > 0 && (
            <div className="bg-brand-main-600/10 rounded-md p-4 border border-brand-main-500">
              <div className="flex items-center gap-2 mb-3">
                <MessageSquare className={cn('h-4 w-4', tokenTint.input.text)} />
                <span className="font-medium text-sm text-zinc-200">
                  Per-Message Token Estimates
                </span>
                <Badge
                  variant="outline"
                  className="text-[10px] text-zinc-400 border-brand-main-500"
                >
                  Estimated
                </Badge>
              </div>

              <div className="space-y-2">
                {perMessageTokens.map((tokens, idx) => (
                  <div key={idx} className="flex items-center gap-3">
                    <span className="text-xs text-zinc-400 w-20">
                      Message {idx + 1}
                    </span>
                    <div
                      className={cn(
                        'flex-1 h-2.5 rounded-full overflow-hidden',
                        vizTrack,
                      )}
                    >
                      <div
                        className={cn('h-full rounded-full', tokenTint.input.bar)}
                        style={{
                          width: `${Math.min((tokens / Math.max(...perMessageTokens)) * 100, 100)}%`,
                        }}
                      />
                    </div>
                    <span className="font-mono text-xs text-zinc-200 w-16 text-right">
                      {formatTokens(tokens)}
                    </span>
                  </div>
                ))}
              </div>
            </div>
          )}
        </>
      ) : (
        <div className="bg-brand-main-600/10 rounded-md p-4 border border-brand-main-500">
          <div className="flex items-center gap-2 text-zinc-400">
            <Info className="h-4 w-4" />
            <span className="text-sm">
              No detailed token breakdown available for this model.
            </span>
          </div>
          <p className="text-xs text-zinc-500 mt-2">
            {model && model.includes('gpt-4-0613') ? (
              <>
                The <code className="text-zinc-400">gpt-4-0613</code> model does
                not return detailed token breakdown. Try using newer models like{' '}
                <code className="text-zinc-400">gpt-4-turbo</code>,{' '}
                <code className="text-zinc-400">gpt-4o</code>, or{' '}
                <code className="text-zinc-400">o1</code> for cached/reasoning
                token details.
              </>
            ) : model &&
              (model.includes('gpt-3.5') || model.includes('gpt-4-0314')) ? (
              <>
                Older OpenAI models do not return detailed token breakdown. Use{' '}
                <code className="text-zinc-400">gpt-4-turbo</code>,{' '}
                <code className="text-zinc-400">gpt-4o</code>, or newer for
                detailed breakdowns.
              </>
            ) : (
              <>
                Detailed breakdown (cached tokens, reasoning tokens, etc.) is
                available for newer models with prompt caching or reasoning
                capabilities.
              </>
            )}
          </p>
        </div>
      )}
    </div>
  )
}

// Helper to extract text from a content part (handles {type, text} format)
function extractTextFromContentPart(part: any): string {
  if (typeof part === 'string') return part
  if (part.text) return part.text
  if (part.value) return part.value
  if (part.content && typeof part.content === 'string') return part.content
  return ''
}

// Helper to extract text content from various data structures
function extractFormattedContent(data: any): { role?: string; text: string }[] {
  if (!data) return []

  let parsed = data
  if (typeof data === 'string') {
    const parsedData = safeJsonParse<any>(data, null)
    if (parsedData === null) {
      // Plain text, return as-is
      return [{ text: data }]
    }
    parsed = parsedData
  }

  // Handle array of content parts directly (e.g., [{"type":"text","text":"..."}])
  if (Array.isArray(parsed)) {
    // Check if this is an array of content parts (has type/text structure)
    const isContentPartsArray = parsed.every(
      (item: any) => typeof item === 'object' && (item.type || item.text),
    )

    if (isContentPartsArray) {
      const texts = parsed
        .map((part: any) => extractTextFromContentPart(part))
        .filter(Boolean)
      if (texts.length > 0) {
        return [{ text: texts.join('\n') }]
      }
    }

    // Handle array of messages (chat format with role/content)
    return parsed
      .flatMap((msg: any) => {
        if (typeof msg === 'string') return [{ text: msg }]

        // Handle nested message structure (e.g., { index: 0, message: { role, content } })
        if (msg.message !== undefined) {
          const innerMsg = msg.message
          if (typeof innerMsg.content === 'string') {
            return [{ role: innerMsg.role, text: innerMsg.content }]
          }
          if (Array.isArray(innerMsg.content)) {
            const texts = innerMsg.content
              .map((c: any) => extractTextFromContentPart(c))
              .filter(Boolean)
            if (texts.length > 0) {
              return [{ role: innerMsg.role, text: texts.join('\n') }]
            }
          }
        }

        // Message with content field
        if (msg.content !== undefined) {
          if (typeof msg.content === 'string') {
            return [{ role: msg.role, text: msg.content }]
          }
          if (Array.isArray(msg.content)) {
            const texts = msg.content
              .map((c: any) => extractTextFromContentPart(c))
              .filter(Boolean)
            if (texts.length > 0) {
              return [{ role: msg.role, text: texts.join('\n') }]
            }
          }
        }

        // Direct text field
        if (msg.text) return [{ text: msg.text }]

        return []
      })
      .filter((item: any) => item.text)
  }

  // Handle single message object
  if (typeof parsed === 'object' && parsed !== null) {
    // Content field (string or array)
    if (parsed.content !== undefined) {
      if (typeof parsed.content === 'string') {
        return [{ role: parsed.role, text: parsed.content }]
      }
      if (Array.isArray(parsed.content)) {
        const texts = parsed.content
          .map((c: any) => extractTextFromContentPart(c))
          .filter(Boolean)
        if (texts.length > 0) {
          return [{ role: parsed.role, text: texts.join('\n') }]
        }
      }
    }

    // Direct text field
    if (parsed.text) return [{ text: parsed.text }]

    // Message field
    if (parsed.message) {
      if (typeof parsed.message === 'string') return [{ text: parsed.message }]
      if (parsed.message.content)
        return [{ role: parsed.message.role, text: parsed.message.content }]
    }

    // OpenAI completion response format
    if (parsed.choices && Array.isArray(parsed.choices)) {
      return parsed.choices
        .flatMap((choice: any) => {
          if (choice.message?.content) {
            if (typeof choice.message.content === 'string') {
              return [
                { role: choice.message.role, text: choice.message.content },
              ]
            }
            if (Array.isArray(choice.message.content)) {
              const texts = choice.message.content
                .map((c: any) => extractTextFromContentPart(c))
                .filter(Boolean)
              if (texts.length > 0) {
                return [{ role: choice.message.role, text: texts.join('\n') }]
              }
            }
          }
          if (choice.text) return [{ text: choice.text }]
          if (choice.delta?.content)
            return [{ role: choice.delta.role, text: choice.delta.content }]
          return []
        })
        .filter((item: any) => item.text)
    }
  }

  // Fallback: return as plain text
  return [
    {
      text:
        typeof parsed === 'string' ? parsed : JSON.stringify(parsed, null, 2),
    },
  ]
}

function IOViewer({
  title,
  icon: Icon,
  rawData,
  formattedText,
  viewMode,
  isEmbedding = false,
  allSpans,
  onSelectSpan,
}: {
  title: string
  icon: any
  rawData: any
  formattedText?: string
  viewMode: 'formatted' | 'json'
  isEmbedding?: boolean
  allSpans?: Span[]
  onSelectSpan?: (spanId: string) => void
}) {
  // For formatted view, use pre-extracted text or extract from raw data
  const formattedContent = formattedText
    ? [{ text: formattedText }]
    : extractFormattedContent(rawData)
  const hasContent =
    formattedContent.length > 0 && formattedContent.some((c) => c.text)
  const role = formattedContent.find((c) => c.role)?.role
  const roleColor = roleBadge(role)

  let parsedJson = rawData
  if (typeof rawData === 'string') {
    const parsed = safeJsonParse<any>(rawData, rawData)
    parsedJson = parsed
  }

  // Helper to extract embedding summary from data
  const extractEmbeddingSummary = (data: any) => {
    if (!data) return null

    let parsed = data
    if (typeof data === 'string') {
      const parsedData = safeJsonParse<any>(data, null)
      if (parsedData === null) {
        // If it's already a formatted embedding summary string, just display it
        if (data.includes('dim') || data.includes('Embedding')) {
          return { formatted: data }
        }
        return null
      }
      parsed = parsedData
    }

    // Check if this is a formatted embedding summary string
    if (
      typeof parsed === 'string' &&
      (parsed.includes('dim') || parsed.includes('Embedding'))
    ) {
      return { formatted: parsed }
    }

    // Extract embedding metadata from response structure
    if (parsed.dimension || parsed.magnitude || parsed.hash) {
      return {
        dimension: parsed.dimension,
        magnitude: parsed.magnitude,
        isNormalized: parsed.is_normalized || parsed.isNormalized,
        hash: parsed.hash,
        minValue: parsed.min_value || parsed.minValue,
        maxValue: parsed.max_value || parsed.maxValue,
        meanValue: parsed.mean_value || parsed.meanValue,
      }
    }

    return null
  }

  const renderEmbeddingFormatted = () => {
    const summary = extractEmbeddingSummary(rawData)

    if (summary?.formatted) {
      return (
        <div className="text-sm text-zinc-200 font-mono bg-zinc-800/50 p-3 rounded">
          {summary.formatted}
        </div>
      )
    }

    if (summary) {
      return (
        <div className="space-y-2">
          <div className="grid grid-cols-2 gap-2 text-xs">
            <div className="bg-zinc-800/50 p-2 rounded">
              <span className="text-zinc-400">Dimension:</span>
              <span className="ml-2 text-zinc-200 font-mono">
                {summary.dimension || 'N/A'}
              </span>
            </div>
            <div className="bg-zinc-800/50 p-2 rounded">
              <span className="text-zinc-400">Magnitude:</span>
              <span className="ml-2 text-zinc-200 font-mono">
                {summary.magnitude || 'N/A'}
              </span>
            </div>
            {summary.isNormalized !== undefined && (
              <div className="bg-zinc-800/50 p-2 rounded">
                <span className="text-zinc-400">Normalized:</span>
                <span
                  className={cn(
                    'ml-2 font-mono',
                    summary.isNormalized
                      ? statusTint.success.text
                      : statusTint.warning.text,
                  )}
                >
                  {summary.isNormalized ? 'Yes' : 'No'}
                </span>
              </div>
            )}
            {summary.hash && (
              <div className="bg-zinc-800/50 p-2 rounded">
                <span className="text-zinc-400">Hash:</span>
                <span className="ml-2 text-zinc-200 font-mono text-[10px]">
                  {summary.hash}
                </span>
              </div>
            )}
          </div>
          {(summary.minValue !== undefined ||
            summary.maxValue !== undefined) && (
              <div className="bg-zinc-800/30 p-2 rounded text-xs">
                <span className="text-zinc-400">Range:</span>
                <span className="ml-2 text-zinc-200 font-mono">
                  [{summary.minValue?.toFixed(4) ?? 'N/A'},{' '}
                  {summary.maxValue?.toFixed(4) ?? 'N/A'}]
                </span>
                {summary.meanValue !== undefined && (
                  <>
                    <span className="ml-4 text-zinc-400">Mean:</span>
                    <span className="ml-2 text-zinc-200 font-mono">
                      {summary.meanValue?.toFixed(4)}
                    </span>
                  </>
                )}
              </div>
            )}
        </div>
      )
    }

    // Fallback to displaying the raw content as text
    if (typeof rawData === 'string') {
      return (
        <div className="text-sm text-zinc-200 font-mono bg-zinc-800/50 p-3 rounded whitespace-pre-wrap">
          {rawData}
        </div>
      )
    }

    return (
      <span className="text-xs text-zinc-500">No embedding data captured</span>
    )
  }

  const renderFormatted = () => {
    // For embedding outputs, use special formatting
    if (isEmbedding && title.includes('Output')) {
      return renderEmbeddingFormatted()
    }

    // Structured conversation view (chat roles, tool calls linked to their
    // results, multimodal images) when the payload is message-shaped. Falls
    // back to the flat text view below.
    if (!formattedText && !isEmbedding && hasStructuredConversation(rawData)) {
      return <ConversationView rawData={rawData} allSpans={allSpans} onSelectSpan={onSelectSpan} />
    }

    if (!hasContent) {
      return <span className="text-xs text-zinc-500">No content captured</span>
    }

    return (
      <div className="space-y-3 h-full w-full">
        {formattedContent.map((item, idx) => (
          <div key={idx}>
            <div className="text-xs prose prose-sm w-full max-w-none prose-invert prose-p:m-0 prose-strong:text-brand-main-50 text-brand-main-50">
              <Markdown>{item.text}</Markdown>
            </div>
          </div>
        ))}
      </div>
    )
  }

  const renderJson = () => {
    if (!rawData) {
      return <span className="text-xs text-zinc-500">No data captured</span>
    }

    // If it's an object, use JsonViewer for interactive display
    if (typeof parsedJson === 'object' && parsedJson !== null) {
      return <JsonViewer data={parsedJson} />
    }

    // Fallback for non-object data
    return (
      <pre className="text-xs prose font-mono text-zinc-300 whitespace-pre-wrap break-all">
        {String(rawData)}
      </pre>
    )
  }

  return (
    <div className="bg-brand-main-600/10 rounded-md p-2 border border-brand-main-500">
      <div className="flex items-center gap-2 ">
        <Icon className="h-4 w-4 text-brand-main-200" />
        <span className="font-medium text-sm text-zinc-200">{title}</span>
        {isEmbedding && title.includes('Output') && (
          <Badge
            variant="outline"
            className={cn(
              'text-[10px] uppercase tracking-wider px-1.5 py-0',
              statusBadge('neutral'),
            )}
          >
            vector
          </Badge>
        )}
        {role && !isEmbedding && (
          <Badge
            variant="outline"
            className={cn(
              'text-[10px] uppercase tracking-wider px-1.5 py-0',
              roleColor,
            )}
          >
            {role}
          </Badge>
        )}
      </div>
      <div className="rounded-md py-2 overflow-auto">
        {viewMode === 'formatted' ? renderFormatted() : renderJson()}
      </div>
    </div>
  )
}

// --- Error Panel ---

function ErrorDeepDivePanel({ span }: { span: Span }) {
  const statusMessage = span.statusMessage || getAttr(span, 'error.message')
  const errorType = getAttr(span, 'error.type')
  const errorRetryable = getAttr(span, 'error.retryable')
  const errorProvider = getAttr(span, 'error.provider')
  const errorCode =
    getAttr(span, 'error.code') || getAttr(span, 'http.status_code')

  if (span.statusCode !== 'ERROR' && span.statusCode?.toUpperCase() !== 'ERROR')
    return null
  if (!statusMessage && !errorType) return null

  // Error categories collapse to two severities — hard failures vs. transient
  // (retryable) — so colour signals "can this recover?" instead of painting a
  // rainbow of nearly-identical reds. The category name still shows in the label.
  const errorTypeStatus: Record<string, 'error' | 'warning' | 'info'> = {
    network: 'warning',
    auth: 'error',
    authentication: 'error',
    rate_limit: 'warning',
    'rate-limit': 'warning',
    timeout: 'warning',
    validation: 'info',
    server: 'error',
    client: 'warning',
  }

  const typeColorClass = errorType
    ? statusBadge(errorTypeStatus[errorType.toLowerCase()] ?? 'error')
    : ''

  return (
    <div className={cn('rounded-lg p-4 border', statusTint.error.bg, statusTint.error.border)}>
      <div className="flex items-center gap-2 mb-3">
        <XCircle className={cn('h-4 w-4', statusTint.error.text)} />
        <span className={cn('font-medium text-sm', statusTint.error.text)}>Error Details</span>
      </div>
      {statusMessage && (
        <div className={cn('rounded-md p-3 mb-3 border', statusTint.error.bg, statusTint.error.border)}>
          <pre className={cn('text-xs font-mono whitespace-pre-wrap break-all', statusTint.error.text)}>
            {statusMessage}
          </pre>
        </div>
      )}
      <div className="flex flex-wrap items-center gap-2">
        {errorType && (
          <Badge
            variant="outline"
            className={cn(
              'text-[10px] uppercase tracking-wider gap-1',
              typeColorClass,
            )}
          >
            <AlertCircle className="h-3 w-3" />
            {errorType}
          </Badge>
        )}
        {errorCode && (
          <Badge
            variant="outline"
            className={cn('text-[10px] gap-1', statusBadge('error'))}
          >
            <Hash className="h-3 w-3" />
            {errorCode}
          </Badge>
        )}
        {errorRetryable !== undefined && errorRetryable !== null && (
          <Badge
            variant="outline"
            className={cn(
              'text-[10px] gap-1',
              errorRetryable === 'true'
                ? statusBadge('warning')
                : statusBadge('neutral'),
            )}
          >
            <RotateCcw className="h-3 w-3" />
            {errorRetryable === 'true' ? 'Retryable' : 'Non-retryable'}
          </Badge>
        )}
        {errorProvider && (
          <Badge
            variant="outline"
            className={cn('text-[10px] gap-1', statusBadge('neutral'))}
          >
            <Server className="h-3 w-3" />
            {errorProvider}
          </Badge>
        )}
      </div>
    </div>
  )
}

// --- Per-Span Cost Badge ---

function SpanCostBadges({ span }: { span: Span }) {
  const costInput = Number(getAttr(span, 'llm.cost.input') || 0)
  const costOutput = Number(getAttr(span, 'llm.cost.output') || 0)
  const costTotal = Number(getAttr(span, 'llm.cost.total') || 0)

  if (costTotal === 0 && costInput === 0 && costOutput === 0) return null

  return (
    <div className="flex items-center gap-2">
      {costTotal > 0 && (
        <Badge
          variant="outline"
          className={cn('text-[10px] gap-1', costBadgeCls)}
        >
          <DollarSign className="h-3 w-3" />
          {formatCost(costTotal)}
        </Badge>
      )}
      {costInput > 0 && (
        <Badge
          variant="outline"
          className={cn('text-[10px] gap-1', costBadgeCls)}
        >
          Input {formatCost(costInput)}
        </Badge>
      )}
      {costOutput > 0 && (
        <Badge
          variant="outline"
          className={cn('text-[10px] gap-1', costBadgeCls)}
        >
          Output {formatCost(costOutput)}
        </Badge>
      )}
    </div>
  )
}

// --- Streaming Metrics Card ---

function StreamingMetricsCard({ span }: { span: Span }) {
  const chunkCount = Number(getAttr(span, 'llm.stream.chunk_count') || 0)
  if (chunkCount === 0) return null

  const ttft = Number(getAttr(span, 'llm.stream.time_to_first_token') || 0)
  const tokensPerSec = Number(
    getAttr(span, 'llm.stream.tokens_per_second') || 0,
  )
  const avgChunkSize = Number(getAttr(span, 'llm.stream.avg_chunk_size') || 0)

  const ttftMs = ttft / 1_000_000 // convert ns to ms
  const ttftColor =
    ttftMs < 200
      ? statusTint.success.text
      : ttftMs < 500
        ? statusTint.warning.text
        : statusTint.error.text
  const ttftBg =
    ttftMs < 200
      ? statusTint.success.bar
      : ttftMs < 500
        ? statusTint.warning.bar
        : statusTint.error.bar

  return (
    <div className="bg-brand-main-600/20 rounded-lg p-4 border border-brand-main-500">
      <div className="flex items-center gap-2 mb-3">
        <Radio className="h-4 w-4 text-brand-main-200" />
        <span className="font-medium text-sm text-zinc-200">
          Streaming Metrics
        </span>
      </div>
      <div className="grid grid-cols-2 gap-3">
        {ttft > 0 && (
          <div>
            <span className="text-xs text-zinc-400">Time to First Token</span>
            <div className="flex items-center gap-2 mt-1">
              <div className="flex-1 h-2 bg-brand-main-700 rounded-full overflow-hidden">
                <div
                  className={cn('h-full rounded-full', ttftBg)}
                  style={{ width: `${Math.min((ttftMs / 1000) * 100, 100)}%` }}
                />
              </div>
              <span className={cn('text-xs font-mono', ttftColor)}>
                {ttftMs.toFixed(0)}ms
              </span>
            </div>
          </div>
        )}
        {tokensPerSec > 0 && (
          <div>
            <span className="text-xs text-zinc-400">Throughput</span>
            <p className="text-sm font-mono text-zinc-200 mt-1">
              {tokensPerSec.toFixed(1)} tok/s
            </p>
          </div>
        )}
        <div>
          <span className="text-xs text-zinc-400">Chunks</span>
          <p className="text-sm font-mono text-zinc-200 mt-1">
            {chunkCount.toLocaleString()}
          </p>
        </div>
        {avgChunkSize > 0 && (
          <div>
            <span className="text-xs text-zinc-400">Avg Chunk Size</span>
            <p className="text-sm font-mono text-zinc-200 mt-1">
              {avgChunkSize.toFixed(1)} tokens
            </p>
          </div>
        )}
      </div>
    </div>
  )
}

// --- Cache Summary Card ---

function CacheSummaryCard({ spans }: { spans: Span[] }) {
  const cacheSpans = spans.filter(
    (s) =>
      s.spanName.startsWith('cache.') || getAttr(s, 'cache.hit') !== undefined,
  )
  if (cacheSpans.length === 0) return null

  const cacheHitSpan = cacheSpans.find(
    (s) => getAttr(s, 'cache.hit') === 'true',
  )
  const isHit = !!cacheHitSpan
  const cacheSpan = cacheHitSpan || cacheSpans[0]

  const cacheType =
    getAttr(cacheSpan, 'cache.type') ||
    getAttr(cacheSpan, 'cache.backend') ||
    'unknown'
  const latency = cacheSpan.duration
  const similarityScore = Number(
    getAttr(cacheSpan, 'cache.similarity_score') || 0,
  )
  const savings = Number(getAttr(cacheSpan, 'cache.savings') || 0)

  return (
    <div className="bg-brand-main-600/10 rounded-md p-4 border border-brand-main-500">
      <div className="flex items-center gap-2 mb-3">
        <Database className="h-4 w-4 text-brand-main-200" />
        <span className="font-medium text-sm text-zinc-200">
          Cache Performance
        </span>
      </div>
      <div className="grid grid-cols-2 gap-3 text-xs">
        <div className="flex items-center gap-2">
          <span className="text-zinc-400">Status:</span>
          <Badge
            variant="outline"
            className={cn(
              'text-[10px] gap-1',
              isHit ? statusBadge('success') : statusBadge('warning'),
            )}
          >
            {isHit ? 'HIT' : 'MISS'}
          </Badge>
        </div>
        <div className="flex items-center gap-2">
          <span className="text-zinc-400">Type:</span>
          <span className="font-mono text-zinc-200">{cacheType}</span>
        </div>
        <div className="flex items-center gap-2">
          <span className="text-zinc-400">Latency:</span>
          <span className="font-mono text-zinc-200">
            {formatDuration(latency)}
          </span>
        </div>
        {similarityScore > 0 && (
          <div className="flex items-center gap-2">
            <span className="text-zinc-400">Similarity:</span>
            <span className="font-mono text-zinc-200">
              {(similarityScore * 100).toFixed(1)}%
            </span>
          </div>
        )}
        {savings > 0 && (
          <div className="flex items-center gap-2">
            <span className="text-zinc-400">Savings:</span>
            <span className={cn('font-mono', statusTint.success.text)}>
              {formatCost(savings)}
            </span>
          </div>
        )}
      </div>
    </div>
  )
}

// --- Views ---

function TraceExecutionSummary({ spans }: { spans: Span[] }) {
  const summary = extractTraceSummary(spans)
  const [ioViewMode, setIoViewMode] = useState<'formatted' | 'json'>(
    'formatted',
  )
  const navigate = Route.useNavigate()
  const traceId = spans[0]?.traceId ?? ''

  if (!summary) {
    return (
      <div className="flex flex-col items-center justify-center h-64 text-zinc-500 gap-2">
        <Activity className="size-8 opacity-20" />
        <span className="text-xs">No trace summary available</span>
      </div>
    )
  }

  const isError = summary.status?.toUpperCase() === 'ERROR'

  // Detect if this is an embedding trace (the main request, not internal cache operations)
  // Only check the root span (gateway.embeddings) to distinguish from chat completions that use semantic cache
  const rootSpan = spans.find(
    (s) => !s.parentSpanId || !spans.find((p) => p.spanId === s.parentSpanId),
  )
  const isEmbedding =
    rootSpan?.spanName === 'gateway.embeddings' ||
    (rootSpan && getAttr(rootSpan, 'gateway.command.type') === 'Embeddings')

  // Find primary span for output extraction
  const primarySpan =
    spans.find(
      (span) =>
        span.spanName.startsWith('provider.') ||
        getAttr(span, 'observation.type') === 'GENERATION',
    ) || spans[0]

  // Get raw data for JSON view. Prefer the full normalized message array (chat
  // roles + tool calls) so the conversation view can render it structurally.
  const inputRaw =
    getAttr(primarySpan, 'llm.request.messages') ||
    getAttr(primarySpan, 'gen_ai.input.messages') ||
    getAttr(spans[0], 'trace.input') ||
    getAttr(spans[0], 'gen_ai.input.messages') ||
    getAttr(spans[0], 'input')

  // For embeddings, try to get the embedding output format first
  const embeddingOutput = isEmbedding
    ? getAttr(primarySpan, 'embedding.output') ||
    getAttr(primarySpan, 'trace.output') ||
    getAttr(primarySpan, 'output')
    : null

  const outputRawJson =
    embeddingOutput ||
    getAttr(primarySpan, 'llm.response.choices') ||
    getAttr(primarySpan, 'gen_ai.output.messages') ||
    getAttr(primarySpan, 'trace.output') ||
    getAttr(primarySpan, 'output')

  return (
    <TooltipProvider>
      <div className="w-full overflow-hidden flex flex-col h-full scrollbar-macos">
        {/* Header */}
        <div className="shrink-0 border-b border-brand-main-500 px-3.5">
          <div className="flex items-start justify-between">
            <div className="flex items-center gap-3">
              <div className="flex items-center justify-center size-10 rounded-lg bg-brand-main-600 border border-brand-main-500">
                <ProviderDisplay
                  isActive={!isError}
                  providerName={summary.provider}
                />
              </div>
              <div>
                <h2 className="text-lg font-semibold text-white flex items-center">
                  {capitalize(summary.provider)}
                </h2>
                <p className="text-xs text-zinc-400 font-mono">
                  {summary.model}
                </p>
              </div>
            </div>
            <div className="flex gap-2 items-center">
              {isEmbedding && (
                <Badge
                  variant="outline"
                  className={cn('gap-1', statusBadge('neutral'))}
                >
                  <Database className="h-3 w-3" />
                  Embedding
                </Badge>
              )}
              <Badge
                variant={isError ? 'destructive' : 'default'}
                className="gap-1"
              >
                <CheckCircle2 className="h-3 w-3" />
                {summary.status}
              </Badge>
              <Tooltip content="Compare with another trace">
                <Link
                  to="/observability/traces/compare"
                  search={{ a: traceId }}
                  className="inline-flex items-center gap-1 text-[11px] text-white/50 hover:text-white border border-brand-main-500 rounded px-2 py-0.5 transition-colors"
                >
                  <GitCompare className="h-3 w-3" />
                  Compare
                </Link>
              </Tooltip>
            </div>
          </div>

          <div className="grid grid-cols-4 gap-4 p-3 my-3 bg-brand-main-600/10 rounded-lg border border-brand-main-500">
            <div>
              <p className="text-xs text-zinc-400">Duration</p>
              <p className="text-sm font-mono text-zinc-200 flex items-center gap-1">
                <Clock className="h-3.5 w-3.5 text-brand-main-200" />
                {formatDuration(summary.latency)}
              </p>
            </div>
            <div>
              <p className="text-xs text-zinc-400">Total Tokens</p>
              <p className="text-sm font-mono text-zinc-200 flex items-center gap-1">
                <Zap className="h-3.5 w-3.5 text-brand-main-200" />
                {formatTokens(summary.tokens.totalTokens)}
              </p>
            </div>
            <div>
              <p className="text-xs text-zinc-400">Cost</p>
              <p className="text-sm font-mono text-zinc-200 flex items-center gap-1">
                <DollarSign className="h-3.5 w-3.5 text-brand-main-200" />
                {formatCost(summary.cost)}
              </p>
            </div>
            <div>
              <p className="text-xs text-zinc-400">Spans</p>
              <p className="text-sm font-mono text-zinc-200 flex items-center gap-1">
                <Layers className="h-3.5 w-3.5 text-brand-main-200" />
                {spans.length}
              </p>
            </div>
          </div>
        </div>

        {/* Tabs */}
        <Tabs
          defaultValue="io"
          className="flex-1 flex flex-col overflow-hidden"
        >
          <div className="flex items-center justify-between px-3 border-b border-brand-main-500">
            <TabsList
              className={cn(
                'h-auto gap-5 rounded-none bg-transparent p-0',
                ioViewMode === 'json' && 'opacity-40 pointer-events-none',
              )}
            >
              {(
                [
                  { value: 'io', label: 'Overview', Icon: Layers },
                  { value: 'metadata', label: 'Metadata', Icon: Info },
                  { value: 'tokens', label: 'Token Details', Icon: Hash },
                  { value: 'cost', label: 'Cost', Icon: DollarSign },
                  { value: 'scores', label: 'Scores', Icon: Target },
                ] as const
              ).map(({ value, label, Icon }) => (
                <TabsTrigger
                  key={value}
                  value={value}
                  className={cn(
                    'rounded-none border-b-2 border-transparent bg-transparent px-0 pb-2.5 pt-2.5 text-[13px] font-medium text-white/45 transition-colors',
                    'hover:text-white/75 data-[state=active]:border-brand-secondary-400 data-[state=active]:text-white data-[state=active]:shadow-none',
                  )}
                >
                  <span className="flex items-center gap-1.5">
                    <Icon className="size-3.5 opacity-80" />
                    {label}
                  </span>
                </TabsTrigger>
              ))}
            </TabsList>

            {/* Formatted / JSON toggle */}
            <div className="flex items-center rounded bg-brand-main-700 p-1">
              <button
                type="button"
                onClick={() => setIoViewMode('formatted')}
                className={cn(
                  'px-2 py-1.5 text-xs font-medium rounded transition-colors',
                  ioViewMode === 'formatted'
                    ? 'bg-brand-main-500 text-white'
                    : 'text-zinc-400 hover:text-zinc-200',
                )}
              >
                Formatted
              </button>
              <button
                type="button"
                onClick={() => setIoViewMode('json')}
                className={cn(
                  'px-2 py-1.5 text-xs font-medium rounded transition-colors',
                  ioViewMode === 'json'
                    ? 'bg-brand-main-500 text-white'
                    : 'text-zinc-400 hover:text-zinc-200',
                )}
              >
                JSON
              </button>
            </div>
          </div>

          <div className="flex-1 overflow-hidden">
            {ioViewMode === 'json' ? (
              <div className="px-3 py-3 h-full overflow-auto">
                <JsonViewer data={buildRawTrace(spans)} />
              </div>
            ) : (
              <>
                <TabsContent value="io" className="m-0 h-full overflow-hidden">
                  <div className="px-3 h-full overflow-auto space-y-2">
                    {isError && rootSpan && <ErrorDeepDivePanel span={rootSpan} />}
                    <IOViewer
                      title={isEmbedding ? 'Input Text' : 'Input'}
                      icon={MessageSquare}
                      rawData={inputRaw}
                      viewMode={ioViewMode}
                      allSpans={spans}
                      onSelectSpan={(spanId) => navigate({ search: (prev) => ({ ...prev, span: spanId }) })}
                    />
                    <IOViewer
                      title={isEmbedding ? 'Embedding Output' : 'Output'}
                      icon={isEmbedding ? Database : Sparkles}
                      rawData={outputRawJson}
                      viewMode={ioViewMode}
                      isEmbedding={isEmbedding}
                      allSpans={spans}
                      onSelectSpan={(spanId) => navigate({ search: (prev) => ({ ...prev, span: spanId }) })}
                    />
                    <AgentRunSummary spans={spans} />
                    <CacheSummaryCard spans={spans} />
                  </div>
                </TabsContent>

                <TabsContent value="metadata" className="m-0 h-full overflow-auto">
                  <div className="px-3 space-y-3">
                    {/* Trace Info */}
                    <div className="bg-brand-main-600/10 rounded-md p-2 border border-brand-main-500">
                      <div className="flex items-center gap-2">
                        <Info className="h-4 w-4 text-brand-main-200" />
                        <span className="font-medium text-sm text-zinc-200">
                          Trace Information
                        </span>
                      </div>
                      <div className="space-y-0">
                        <AttributeRow
                          label="Trace ID"
                          value={spans[0]?.traceId || 'N/A'}
                        />
                        <AttributeRow
                          label="Log ID"
                          value={summary.correlationId || 'N/A'}
                        >
                          <Tooltip content="View Log">
                            <Button
                              variant="ghost"
                              size="icon"
                              className="p-0.5 size-6 hover:bg-brand-main-600 cursor-pointer"
                              onClick={() => {
                                navigate({
                                  to: '/observability/logs',
                                  search: (prev) => ({
                                    ...prev,
                                    log: summary.correlationId,
                                  }),
                                })
                              }}
                            >
                              <ExternalLink size={10} className=" size-3" />
                            </Button>
                          </Tooltip>
                        </AttributeRow>
                        <AttributeRow
                          label="User ID"
                          value={
                            getAttr(spans[0], 'user.id') ||
                            getAttr(spans[0], 'trace.user_id') ||
                            'N/A'
                          }
                        />
                        <AttributeRow
                          label="Session ID"
                          value={
                            getAttr(spans[0], 'session.id') ||
                            getAttr(spans[0], 'trace.session_id') ||
                            'N/A'
                          }
                        />
                        <AttributeRow
                          label="Tenant ID"
                          value={getAttr(spans[0], 'tenant.id') || 'N/A'}
                        />
                        <AttributeRow
                          label="Start Time"
                          value={dayjs(
                            spans[0]?.timestamp
                              ? new Date(
                                (typeof spans[0].timestamp.seconds === 'bigint'
                                  ? safeBigIntToNumber(spans[0].timestamp.seconds)
                                  : Number(spans[0].timestamp.seconds)) * 1000,
                              )
                              : new Date(),
                          ).format('MMM D, YYYY HH:mm:ss.SSS')}
                        />
                        {(() => {
                          // Calculate end time from max span end
                          const lastSpan = spans.reduce((latest, s) => {
                            if (!s.timestamp) return latest
                            const sEnd =
                              (typeof s.timestamp.seconds === 'bigint'
                                ? safeBigIntToNumber(s.timestamp.seconds)
                                : Number(s.timestamp.seconds || 0)) *
                              1000 +
                              Number(s.duration || 0) / 1_000_000
                            const latestEnd = latest
                              ? (typeof latest.timestamp!.seconds === 'bigint'
                                ? safeBigIntToNumber(latest.timestamp!.seconds)
                                : Number(latest.timestamp!.seconds || 0)) *
                              1000 +
                              Number(latest.duration || 0) / 1_000_000
                              : 0
                            return sEnd > latestEnd ? s : latest
                          }, spans[0])
                          if (lastSpan?.timestamp) {
                            const endMs =
                              (typeof lastSpan.timestamp.seconds === 'bigint'
                                ? safeBigIntToNumber(lastSpan.timestamp.seconds)
                                : Number(lastSpan.timestamp.seconds || 0)) *
                              1000 +
                              Number(lastSpan.duration || 0) / 1_000_000
                            return (
                              <AttributeRow
                                label="End Time"
                                value={dayjs(new Date(endMs)).format(
                                  'MMM D, YYYY HH:mm:ss.SSS',
                                )}
                              />
                            )
                          }
                          return null
                        })()}
                        <AttributeRow
                          label="Duration"
                          value={formatDuration(summary.latency)}
                        />
                        <AttributeRow
                          label="Span Count"
                          value={String(spans.length)}
                        />
                        <AttributeRow
                          label="Error Count"
                          value={String(
                            spans.filter(
                              (s) => s.statusCode?.toUpperCase() === 'ERROR',
                            ).length,
                          )}
                        />
                      </div>
                    </div>

                    {/* Model Resolution */}
                    {(() => {
                      const root = spans[0]
                      const requestedModel =
                        getAttr(root, 'llm.request.model') ||
                        getAttr(root, 'model.requested')
                      const servedModel =
                        getAttr(root, 'llm.response.model') ||
                        getAttr(root, 'model.resolved') ||
                        getAttr(root, 'model.served')
                      const strategy =
                        getAttr(root, 'resolution.strategy') ||
                        getAttr(root, 'model.resolution_strategy')
                      const resolutionDuration = getAttr(
                        root,
                        'resolution.duration',
                      )
                      const fallbackTriggered =
                        getAttr(root, 'fallback.triggered') === 'true'
                      const fallbackAttempt = getAttr(root, 'fallback.attempt')
                      const fallbackReason = getAttr(root, 'fallback.reason')

                      if (!requestedModel && !servedModel) return null

                      return (
                        <div className="bg-brand-main-600/10 rounded-md p-2 border border-brand-main-500">
                          <div className="flex items-center gap-2">
                            <Layers className="h-4 w-4 text-brand-main-200" />
                            <span className="font-medium text-sm text-zinc-200">
                              Model Resolution
                            </span>
                          </div>
                          <div className="space-y-0">
                            {requestedModel &&
                              servedModel &&
                              requestedModel !== servedModel ? (
                              <div className="flex items-center justify-between gap-2 py-2 border-b border-brand-main-500">
                                <span className="text-xs font-medium text-zinc-400">
                                  Resolution
                                </span>
                                <div className="flex items-center gap-2 text-xs font-mono">
                                  <span className={statusTint.neutral.text}>
                                    {requestedModel}
                                  </span>
                                  <ArrowRight className="h-3 w-3 text-zinc-500" />
                                  <span className={statusTint.info.text}>
                                    {servedModel}
                                  </span>
                                </div>
                              </div>
                            ) : (
                              <AttributeRow
                                label="Model"
                                value={servedModel || requestedModel || 'N/A'}
                              />
                            )}
                            {strategy && (
                              <div className="flex items-center justify-between gap-2 py-2 border-b border-brand-main-500 last:border-0">
                                <span className="text-xs font-medium text-zinc-400">
                                  Strategy
                                </span>
                                <Badge
                                  variant="outline"
                                  className="text-[10px] text-zinc-300 border-zinc-500/30 bg-zinc-500/10"
                                >
                                  {strategy}
                                </Badge>
                              </div>
                            )}
                            {resolutionDuration && (
                              <AttributeRow
                                label="Resolution Duration"
                                value={formatDuration(Number(resolutionDuration))}
                              />
                            )}
                            {fallbackTriggered && (
                              <>
                                <div className="flex items-center justify-between gap-2 py-2 border-b border-brand-main-500 last:border-0">
                                  <span className="text-xs font-medium text-zinc-400">
                                    Fallback
                                  </span>
                                  <Badge
                                    variant="outline"
                                    className={cn('text-[10px]', statusBadge('warning'))}
                                  >
                                    Triggered
                                  </Badge>
                                </div>
                                {fallbackAttempt && (
                                  <AttributeRow
                                    label="Attempt"
                                    value={fallbackAttempt}
                                  />
                                )}
                                {fallbackReason && (
                                  <AttributeRow
                                    label="Reason"
                                    value={fallbackReason}
                                  />
                                )}
                              </>
                            )}
                          </div>
                        </div>
                      )
                    })()}

                    {/* Environment */}
                    {(() => {
                      const root = spans[0]
                      const environment =
                        getAttr(root, 'deployment.environment') ||
                        root.resourceAttributes?.['deployment.environment']
                      const serviceName =
                        root.serviceName ||
                        root.resourceAttributes?.['service.name']
                      const tagsRaw = getAttr(root, 'trace.tags')
                      const tags = safeJsonParse<string[]>(tagsRaw, [])

                      if (!environment && !serviceName && tags.length === 0)
                        return null

                      return (
                        <div className="bg-brand-main-600/10 rounded-md p-2 border border-brand-main-500">
                          <div className="flex items-center gap-2">
                            <Server className="h-4 w-4 text-brand-main-200" />
                            <span className="font-medium text-sm text-zinc-200">
                              Environment
                            </span>
                          </div>
                          <div className="space-y-0">
                            {environment && (
                              <AttributeRow
                                label="Environment"
                                value={environment}
                              />
                            )}
                            {serviceName && (
                              <AttributeRow label="Service" value={serviceName} />
                            )}
                            {tags.length > 0 && (
                              <div className="flex items-center justify-between gap-2 py-2 border-b border-brand-main-500 last:border-0">
                                <span className="text-xs font-medium text-zinc-400">
                                  Tags
                                </span>
                                <div className="flex flex-wrap gap-1 justify-end">
                                  {tags.map((tag, i) => (
                                    <Badge
                                      key={i}
                                      variant="outline"
                                      className="text-[10px] gap-1 text-zinc-300 border-zinc-500/30 bg-zinc-500/10"
                                    >
                                      <Tag className="h-2.5 w-2.5" />
                                      {tag}
                                    </Badge>
                                  ))}
                                </div>
                              </div>
                            )}
                          </div>
                        </div>
                      )
                    })()}

                    {/* Custom Metadata */}
                    {(() => {
                      const root = spans[0]
                      const metadataRaw = getAttr(root, 'trace.metadata')
                      const metadata = safeJsonParse<Record<string, any>>(
                        metadataRaw,
                        {},
                      )

                      if (!metadata || Object.keys(metadata).length === 0)
                        return null

                      return (
                        <div className="bg-brand-main-600/10 rounded-md p-2 border border-brand-main-500">
                          <div className="flex items-center gap-2">
                            <Code className="h-4 w-4 text-brand-main-200" />
                            <span className="font-medium text-sm text-zinc-200">
                              Custom Metadata
                            </span>
                          </div>
                          <div className="space-y-0">
                            {Object.entries(metadata).map(([key, value]) => (
                              <AttributeRow
                                key={key}
                                label={key}
                                value={
                                  typeof value === 'object'
                                    ? JSON.stringify(value)
                                    : String(value)
                                }
                              />
                            ))}
                          </div>
                        </div>
                      )
                    })()}

                    {/* Model Parameters */}
                    {(() => {
                      const root = spans[0]
                      const paramsRaw =
                        getAttr(root, 'llm.request.model_parameters') ||
                        getAttr(root, 'modelParameters')
                      const params = safeJsonParse<Record<string, any>>(
                        paramsRaw,
                        {},
                      )

                      if (!params || Object.keys(params).length === 0) return null

                      return (
                        <div className="bg-brand-main-600/10 rounded-md p-2 border border-brand-main-500">
                          <div className="flex items-center gap-2">
                            <Gauge className="h-4 w-4 text-brand-main-200" />
                            <span className="font-medium text-sm text-zinc-200">
                              Model Parameters
                            </span>
                          </div>
                          <div className="rounded-md py-2">
                            <JsonViewer data={params} />
                          </div>
                        </div>
                      )
                    })()}
                  </div>
                </TabsContent>

                <TabsContent value="tokens" className="m-0 h-full overflow-auto">
                  <div className="px-3 space-y-4">
                    {/* Token Summary */}
                    <div className="grid grid-cols-4 gap-2">
                      <div className="bg-brand-main-600/20 rounded-md px-4 py-2 border border-brand-main-500">
                        <span className="text-xs text-zinc-400">Input Tokens</span>
                        <p className="text-lg font-mono text-zinc-200">
                          {formatTokens(summary.tokens.inputTokens)}
                        </p>
                      </div>
                      <div className="bg-brand-main-600/20 rounded-md px-4 py-2 border border-brand-main-500">
                        <span className="text-xs text-zinc-400">Output Tokens</span>
                        <p className="text-lg font-mono text-zinc-200">
                          {formatTokens(summary.tokens.outputTokens)}
                        </p>
                      </div>
                      <div className="bg-brand-main-600/20 rounded-md px-4 py-2 border border-brand-main-500">
                        <span className="text-xs text-zinc-400">Total Tokens</span>
                        <p className="text-lg font-mono text-zinc-200">
                          {formatTokens(summary.tokens.totalTokens)}
                        </p>
                      </div>
                      <div className="bg-brand-main-600/20 rounded-md px-4 py-2 border border-brand-main-500">
                        <span className="text-xs text-zinc-400">
                          Estimated Cost
                        </span>
                        <p className="text-lg font-mono text-zinc-200 mt-1">
                          {formatCost(summary.cost)}
                        </p>
                      </div>
                    </div>

                    {/* Token Breakdown Visualization */}
                    <TokenBreakdownSection
                      spans={spans}
                      inputTokens={summary.tokens.inputTokens}
                      outputTokens={summary.tokens.outputTokens}
                    />
                  </div>
                </TabsContent>

                <TabsContent value="cost" className="m-0 h-full overflow-auto">
                  <div className="p-3">
                    <TraceCostBreakdown
                      spans={spans}
                      onSelectSpan={(spanId) =>
                        navigate({
                          search: (prev) => ({ ...prev, span: spanId }),
                          replace: true,
                        })
                      }
                    />
                  </div>
                </TabsContent>

                <TabsContent value="scores" className="m-0 h-full overflow-auto">
                  <div className="p-4">
                    <ScoresPanel traceId={traceId} />
                    <AnnotationsPanel traceId={traceId} />
                  </div>
                </TabsContent>
              </>
            )}
          </div>
        </Tabs>
      </div>
    </TooltipProvider>
  )
}

// Helper to group attributes by prefix
function groupSpanAttributes(attributes: Record<string, any>) {
  const groups: Record<string, Record<string, any>> = {
    cache: {},
    model: {},
    request: {},
    response: {},
    llm: {},
    cost: {},
    performance: {},
    normalization: {},
    resolution: {},
    business: {},
    http: {},
    ratelimit: {},
    validation: {},
    other: {},
  }

  Object.entries(attributes || {}).forEach(([key, value]) => {
    const prefix = key.split('.')[0]
    if (groups[prefix]) {
      groups[prefix][key] = value
    } else {
      groups.other[key] = value
    }
  })

  return groups
}

function AttributeRow({
  label,
  value,
  onClick,
  children,
}: {
  label: string
  value: string
  onClick?: () => void
  children?: React.ReactNode
}) {
  const parsed =
    value.startsWith('{') || value.startsWith('[')
      ? safeJsonParse<unknown>(value, null)
      : null
  const showJson = parsed !== null && typeof parsed === 'object'

  return (
    <div
      className={cn(
        'flex gap-2 py-2 border-b border-brand-main-500 last:border-0',
        showJson ? 'items-start' : 'items-center justify-between',
      )}
      onClick={onClick}
    >
      <span className="text-xs font-medium text-zinc-400 shrink-0 pt-px">
        {label}
      </span>
      {showJson ? (
        <div className="flex-1 min-w-0 bg-brand-main-600/20 p-2 rounded overflow-x-auto">
          <JsonViewer data={parsed} collapsed showControls={false} />
        </div>
      ) : (
        <span className="text-xs font-mono whitespace-pre-wrap text-zinc-200 break-all text-right flex-1 min-w-0">
          {value}
        </span>
      )}
      {children}
    </div>
  )
}

function MetricsCard({
  title,
  icon: Icon,
  metrics,
}: {
  title: string
  icon: React.ElementType
  metrics: Record<string, unknown>
}) {
  return (
    <div className="bg-brand-main-600/20 rounded-lg p-4 border border-brand-main-500">
      <div className="flex items-center gap-2 mb-3">
        <Icon className="h-4 w-4 text-brand-main-200" />
        <span className="font-medium text-sm text-zinc-200">{title}</span>
      </div>
      <div className="space-y-2">
        {Object.entries(metrics).map(([key, value]) => (
          <div key={key} className="flex justify-between items-center">
            <span className="text-xs text-zinc-400">{key}</span>
            <span className="text-xs font-mono text-zinc-200">
              {typeof value === 'boolean'
                ? value
                  ? 'Yes'
                  : 'No'
                : String(value)}
            </span>
          </div>
        ))}
      </div>
    </div>
  )
}

// Best-effort decode of a span attribute (JSON array/object or plain text)
// into a dataset-item field.
function attrToJsonObject(raw: string, key: string): JsonObject {
  const trimmed = raw.trim()
  if (trimmed.startsWith('[') || trimmed.startsWith('{')) {
    try {
      const parsed = JSON.parse(trimmed)
      if (Array.isArray(parsed)) return { [key]: parsed }
      if (parsed && typeof parsed === 'object') return parsed as JsonObject
    } catch {
      // fall through to plain text
    }
  }
  return { [key]: raw }
}

const GUARDRAIL_OUTCOME_STYLE: Record<
  GuardrailCheck['outcome'],
  { label: string; text: string; bg: string; border: string }
> = {
  pass: { label: 'Pass', text: 'text-emerald-300', bg: 'bg-emerald-500/10', border: 'border-emerald-500/25' },
  block: { label: 'Block', text: 'text-red-400', bg: 'bg-red-500/10', border: 'border-red-500/25' },
  flag: { label: 'Flag', text: 'text-amber-300', bg: 'bg-amber-500/10', border: 'border-amber-500/25' },
  unknown: { label: 'Ran', text: 'text-white/60', bg: 'bg-brand-main-800/40', border: 'border-brand-main-600' },
}

/**
 * Safety summary above the raw event log: guardrail / policy / moderation
 * checks recorded as span events, shown as pass/block/flag rows with the rule
 * that fired and how long the check took.
 */
function GuardrailSummaryPanel({
  guardrails,
}: {
  guardrails: ReturnType<typeof summarizeGuardrails>
}) {
  return (
    <div
      className={cn(
        'mb-4 rounded border',
        guardrails.hasBlock ? 'border-red-500/30 bg-red-500/5' : 'border-brand-main-600 bg-brand-main-800/30',
      )}
    >
      <div className="flex items-center gap-2 px-3 py-2 border-b border-brand-main-700">
        <Shield className={cn('h-4 w-4', guardrails.hasBlock ? 'text-red-400' : 'text-brand-secondary-300')} />
        <span className="text-xs font-medium text-white">Guardrails</span>
        <span className="text-[11px] text-white/45">
          {guardrails.passed} pass · {guardrails.blocked} block · {guardrails.flagged} flag
        </span>
      </div>
      <div className="divide-y divide-brand-main-800/60">
        {guardrails.checks.map((check, i) => {
          const style = GUARDRAIL_OUTCOME_STYLE[check.outcome]
          return (
            <div key={i} className="flex items-center gap-3 px-3 py-2">
              <span
                className={cn(
                  'rounded border px-1.5 py-0.5 text-[10px] font-medium uppercase tracking-wide',
                  style.text,
                  style.bg,
                  style.border,
                )}
              >
                {style.label}
              </span>
              <div className="min-w-0 flex-1">
                <div className="truncate text-xs text-white" title={check.name}>
                  {check.rule || check.name}
                </div>
                {check.detail && (
                  <div className="truncate text-[11px] text-white/45" title={check.detail}>
                    {check.detail}
                  </div>
                )}
              </div>
              {check.latencyMs != null && (
                <span className="font-mono text-[11px] text-white/35">{check.latencyMs}ms</span>
              )}
            </div>
          )
        })}
      </div>
    </div>
  )
}

// eventTone maps a span-event name to a semantic tint + icon. Color is a signal
// (error/warn/start/end), not decoration — everything else is neutral.
function eventTone(name: string): {
  tint: { text: string; bg: string; border: string }
  Icon: typeof Activity
} {
  const n = name.toLowerCase()
  if (n.includes('error') || n.includes('exception') || n.includes('fail'))
    return { tint: statusTint.error, Icon: AlertCircle }
  if (n.includes('warn') || n.includes('block') || n.includes('violation') || n.includes('denied'))
    return { tint: statusTint.warning, Icon: AlertTriangle }
  if (n.includes('start') || n.includes('begin') || n.includes('issued') || n.includes('request'))
    return { tint: statusTint.info, Icon: Play }
  if (n.includes('end') || n.includes('complete') || n.includes('received') || n.includes('done') || n.includes('success'))
    return { tint: statusTint.success, Icon: CheckCircle2 }
  return { tint: statusTint.neutral, Icon: Radio }
}

// SpanEventRow is one node on the events timeline. Self-contained so its expand
// state is a real component hook (the previous inline map() called useState per
// iteration, which violated the Rules of Hooks).
function SpanEventRow({
  event,
  spanStart,
}: {
  event: { name: string; timestamp: any; attributes?: Record<string, any> }
  spanStart: any
}) {
  const [open, setOpen] = useState(false)
  const { tint, Icon } = eventTone(event.name)
  const attrCount = event.attributes ? Object.keys(event.attributes).length : 0

  let rel = ''
  try {
    const d = timestampToMs(event.timestamp) - timestampToMs(spanStart)
    rel = d < 1000 ? `+${d.toFixed(0)}ms` : `+${(d / 1000).toFixed(2)}s`
  } catch {
    rel = ''
  }
  const abs = formatTimestamp(event.timestamp).split(' ')[1] ?? ''

  return (
    <div className="relative pl-7">
      {/* Node on the rail. The ring matches the panel background so the rail
          line reads as passing behind the node. */}
      <span
        aria-hidden
        className={cn(
          'absolute left-[7px] top-3 size-2.5 rounded-full border ring-4 ring-brand-main-900',
          tint.bg,
          tint.border,
        )}
      />
      <div
        className={cn(
          'rounded-lg border bg-brand-main-800/40 transition-colors',
          'border-brand-main-500/70 hover:bg-brand-main-700/30',
        )}
      >
        <button
          type="button"
          disabled={attrCount === 0}
          onClick={() => setOpen((o) => !o)}
          className="flex w-full items-center gap-2.5 px-3 py-2 text-left disabled:cursor-default"
        >
          <Icon className={cn('size-3.5 shrink-0', tint.text)} />
          <span className="truncate text-[13px] font-medium text-zinc-100">
            {humanizeSpanName(event.name)}
          </span>
          <span className="ml-auto flex items-center gap-2.5 pl-2">
            {attrCount > 0 && (
              <span className="font-mono text-[10px] text-white/30">{attrCount} attr</span>
            )}
            <span className={cn('font-mono text-[11px] tabular-nums', tint.text)}>{rel}</span>
            <span className="font-mono text-[10px] tabular-nums text-white/30">{abs}</span>
            {attrCount > 0 && (
              <ChevronRight
                className={cn(
                  'size-3.5 text-white/30 transition-transform',
                  open && 'rotate-90',
                )}
              />
            )}
          </span>
        </button>
        {open && attrCount > 0 && (
          <div className="border-t border-brand-main-500/60 px-3 py-2">
            {Object.entries(event.attributes!).map(([k, v]) => (
              <AttributeDisplay key={k} attrKey={k} value={v} />
            ))}
          </div>
        )}
      </div>
    </div>
  )
}

function SpanDetailView({ span }: { span: Span }) {
  const navigate = Route.useNavigate()
  const [datasetPayload, setDatasetPayload] =
    useState<AddToDatasetPayload | null>(null)
  const [attrSearch, setAttrSearch] = useState('')

  const displayConfig = getSpanDisplayConfig(span)
  const isCached = getAttr(span, 'cache.hit') === 'true'

  // Group attributes
  const groupedAttributes = groupSpanAttributes(span.spanAttributes)

  // Extract events from span (will be available after proto regeneration)
  // For now, cast to any to access the events field that may exist
  const spanAny = span as any
  const events: Array<{
    name: string
    timestamp: any
    attributes?: Record<string, any>
  }> =
    spanAny.events?.map((e: any) => ({
      name: e.name,
      timestamp: e.timestamp,
      attributes: e.attributes,
    })) || []

  const guardrails = summarizeGuardrails(events as RawSpanEvent[])

  // Tab counts so each tab advertises how much it holds.
  const attributeCount = Object.keys(span.spanAttributes ?? {}).length
  const resourceCount = Object.keys(span.resourceAttributes ?? {}).length

  const handleBackToSummary = () => {
    navigate({
      search: (prev) => ({
        ...prev,
        span: undefined,
      }),
    })
  }

  return (
    <div className="w-full overflow-hidden flex flex-col h-full">
      {/* Header */}
      <div className="shrink-0 border-b border-brand-main-500 px-3.5">
        <div className="flex items-start justify-between">
          <div className="flex items-center gap-3">
            <Button
              variant="ghost"
              size="icon"
              onClick={handleBackToSummary}
              className="h-8 w-8 hover:bg-brand-main-600"
              title="Back to Summary"
            >
              <ArrowLeft className="h-4 w-4" />
            </Button>
            {(() => {
              const CategoryIcon = categoryIcons[displayConfig.category]
              const colors = categoryColors[displayConfig.category]
              const isProvider = displayConfig.category === 'provider'
              return (
                <div className="flex items-center justify-center size-10 rounded-lg bg-brand-main-600 border border-brand-main-500">
                  {isProvider && displayConfig.provider ? (
                    <ProviderDisplay
                      isActive={span.statusCode === 'Ok'}
                      providerName={displayConfig.provider}
                    />
                  ) : (
                    <CategoryIcon className={cn('h-5 w-5', colors.text)} />
                  )}
                </div>
              )
            })()}
            <div>
              <h2 className="text-lg font-semibold text-white flex items-center">
                {displayConfig.title}
              </h2>
              {displayConfig.subtitle && (
                <p className="text-xs text-zinc-400 font-mono">
                  {displayConfig.subtitle}
                </p>
              )}
            </div>
          </div>
          <div className="flex gap-2">
            <Badge
              variant="outline"
              className={cn(
                'gap-1',
                categoryColors[displayConfig.category].text,
                categoryColors[displayConfig.category].border,
                categoryColors[displayConfig.category].bg,
              )}
            >
              {(() => {
                const Icon = categoryIcons[displayConfig.category]
                return <Icon className="h-3 w-3" />
              })()}
              {categoryLabels[displayConfig.category]}
            </Badge>
            <Badge
              variant={span.statusCode === 'Ok' ? 'default' : 'destructive'}
              className="gap-1"
            >
              <CheckCircle2 className="h-3 w-3" />
              {span.statusCode}
            </Badge>
            {isCached && (
              <Badge variant="secondary" className="gap-1">
                <Zap className="h-3 w-3" />
                Cached
              </Badge>
            )}
          </div>
        </div>

        <div className="grid grid-cols-4 gap-4 p-3 my-3 bg-brand-main-600/10 rounded-lg border border-brand-main-500">
          <div>
            <p className="text-xs text-zinc-400">Duration</p>
            <p className="text-sm font-mono text-zinc-200 flex items-center gap-1">
              <Clock className="h-3.5 w-3.5 text-brand-main-200" />
              {formatDuration(span.duration)}
            </p>
          </div>
          <div>
            <p className="text-xs text-zinc-400">Tokens</p>
            <p className="text-sm font-mono text-zinc-200 flex items-center gap-1">
              <Zap className="h-3.5 w-3.5 text-brand-main-200" />
              {(() => {
                const raw = getAttr(span, 'llm.tokens.total')
                if (!raw) return '—'
                const count = parseTokenCount(raw)
                return count > 0 ? formatTokens(count) : '—'
              })()}
            </p>
          </div>
          <div>
            <p className="text-xs text-zinc-400">Cost</p>
            <p className="text-sm font-mono text-zinc-200 flex items-center gap-1">
              <DollarSign className="h-3.5 w-3.5 text-brand-main-200" />
              {getAttr(span, 'llm.cost.total')
                ? formatCost(getAttr(span, 'llm.cost.total'))
                : '—'}
            </p>
          </div>
          <div>
            <p className="text-xs text-zinc-400">Category</p>
            <p className="text-sm font-mono text-zinc-200 flex items-center gap-1">
              {(() => {
                const Icon = categoryIcons[displayConfig.category]
                return <Icon className="h-3.5 w-3.5 text-brand-main-200" />
              })()}
              {categoryLabels[displayConfig.category]}
            </p>
          </div>
        </div>

        {/* Per-type span summary (M4-T1): command/url/query/results by category */}
        <div className="my-3">
          <SpanTypeSummaryCard span={span} category={displayConfig.category} />
        </div>

        {/* Per-Span Cost Badges (P0.4) */}
        <SpanCostBadges span={span} />

        {/* Error Deep-Dive Panel (P0.1) */}
        <ErrorDeepDivePanel span={span} />
      </div>

      {/* Span actions: re-run, add to dataset, compare */}
      {(() => {
        const isGen =
          getAttr(span, 'observation.type') === 'GENERATION' ||
          span.spanName?.startsWith('provider.')
        const model =
          getAttr(span, 'llm.model') || getAttr(span, 'gen_ai.response.model')
        // Prefer the structured request messages so the playground can
        // rebuild the full conversation; fall back to the flat input.
        const userPrompt =
          getAttr(span, 'llm.request.messages') ||
          getAttr(span, 'trace.input') ||
          ''
        const rawInput =
          getAttr(span, 'llm.request.messages') ||
          getAttr(span, 'trace.input') ||
          ''
        const rawOutput =
          getAttr(span, 'trace.output') ||
          getAttr(span, 'llm.response.choices') ||
          ''
        return (
          <div className="shrink-0 px-3 pt-2 flex items-center justify-end ">
            <Link
              to="/observability/traces/compare"
              search={{ a: span.traceId }}
              className="inline-flex items-center gap-1 text-[11px] text-white/50 hover:text-brand-secondary-300 border border-brand-main-500 rounded px-2 py-0.5 transition-colors"
            >
              <GitCompare className="h-3 w-3" />
              Compare trace
            </Link>
            {isGen && rawInput && (
              <button
                type="button"
                onClick={() =>
                  setDatasetPayload({
                    input: attrToJsonObject(rawInput, 'messages'),
                    expectedOutput: rawOutput
                      ? attrToJsonObject(rawOutput, 'output')
                      : undefined,
                    metadata: model ? { model } : undefined,
                    sourceTraceId: span.traceId,
                    sourceObservationId: span.spanId,
                  })
                }
                className="inline-flex items-center gap-1 text-[11px] text-white/50 hover:text-brand-secondary-300 border border-brand-main-500 rounded px-2 py-0.5 transition-colors"
              >
                <Database className="h-3 w-3" />
                Add to dataset
              </button>
            )}
            {isGen && (
              <Link
                to="/evaluations/playground"
                search={{
                  model,
                  user: userPrompt,
                  fromTrace: span.traceId,
                  fromSpan: span.spanId,
                }}
                className="inline-flex items-center gap-1 text-[11px] text-white/50 hover:text-brand-secondary-300 border border-brand-main-500 rounded px-2 py-0.5 transition-colors"
              >
                <Play className="h-3 w-3" />
                Re-run in playground
              </Link>
            )}
          </div>
        )
      })()}

      <AddToDatasetDialog
        open={datasetPayload !== null}
        onOpenChange={(open) => !open && setDatasetPayload(null)}
        payload={datasetPayload}
        sourceLabel="trace span"
      />

      {/* Streaming playback (only shown when TTFT + per-token timings present) */}
      {isPlaybackable(span) && (
        <div className="shrink-0 px-3 pt-2">
          <GenerationPlayback span={span} />
        </div>
      )}

      {/* Token-level confidence highlight (only shown when logprobs are present) */}
      {isTokenHighlightable(span) && (
        <div className="shrink-0 px-3 pt-2">
          <TokenHighlight span={span} />
        </div>
      )}

      {/* Tabs */}
      <Tabs
        defaultValue="attributes"
        className="flex-1 flex flex-col overflow-hidden"
      >
        <div className="flex items-center px-4 border-b border-brand-main-500">
          <TabsList className="h-auto gap-5 rounded-none bg-transparent p-0">
            {(
              [
                { value: 'attributes', label: 'Attributes', Icon: Tag, count: attributeCount },
                { value: 'events', label: 'Events', Icon: Activity, count: events.length },
                { value: 'metrics', label: 'Metrics', Icon: Gauge, count: undefined },
                { value: 'resources', label: 'Resources', Icon: Server, count: resourceCount },
              ] as const
            ).map(({ value, label, Icon, count }) => (
              <TabsTrigger
                key={value}
                value={value}
                className={cn(
                  'group relative rounded-none border-b-2 border-transparent bg-transparent px-0 pb-2.5 pt-2 text-[13px] font-medium text-white/45 transition-colors',
                  'hover:text-white/75 data-[state=active]:border-brand-secondary-400 data-[state=active]:text-white data-[state=active]:shadow-none',
                )}
              >
                <span className="flex items-center gap-1.5">
                  <Icon className="size-3.5 opacity-80" />
                  {label}
                  {count !== undefined && count > 0 && (
                    <span className="rounded bg-brand-main-600/40 px-1 font-mono text-[10px] text-white/35 tabular-nums group-data-[state=active]:bg-brand-secondary-500/15 group-data-[state=active]:text-brand-secondary-200/80">
                      {count}
                    </span>
                  )}
                </span>
              </TabsTrigger>
            ))}
          </TabsList>
        </div>

        <div className="flex-1 overflow-hidden">
          <TabsContent
            value="attributes"
            className="m-0 h-full overflow-hidden"
          >
            <div className="px-4 h-full overflow-auto">
              {/* Filter attributes by key or value for fast scanning. */}
              <div className="sticky top-0 z-10 -mx-4 mb-3 bg-brand-main-900/95 px-4 pb-2 pt-1 backdrop-blur">
                <div className="relative">
                  <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-white/30" />
                  <input
                    value={attrSearch}
                    onChange={(e) => setAttrSearch(e.target.value)}
                    placeholder="Filter attributes..."
                    className="h-8 w-full rounded-md border border-brand-main-500 bg-brand-main-800/60 pl-8 pr-3 text-xs text-white/90 placeholder:text-white/30 focus:border-brand-secondary-500 focus:outline-none"
                  />
                </div>
              </div>
              {(() => {
                const q = attrSearch.trim().toLowerCase()
                const improvedGroups = groupAttributesByPrefix(span.spanAttributes)

                // Filter each group's attrs by key or value when searching.
                const groups = Array.from(improvedGroups.entries())
                  .map(([groupName, attrs]) => {
                    const entries = Object.entries(attrs).filter(
                      ([key, value]) =>
                        !q ||
                        key.toLowerCase().includes(q) ||
                        String(value).toLowerCase().includes(q),
                    )
                    return [groupName, entries] as const
                  })
                  .filter(([, entries]) => entries.length > 0)

                if (groups.length === 0) {
                  return (
                    <div className="flex h-32 flex-col items-center justify-center gap-2 text-white/40">
                      <Search className="size-5 text-white/20" />
                      <span className="text-xs">No attributes match "{attrSearch}"</span>
                    </div>
                  )
                }

                return (
                  <Accordion
                    type="multiple"
                    // When searching, expand every matching group so hits are visible.
                    value={q ? groups.map(([g]) => g) : undefined}
                    defaultValue={['LLM', 'Gen AI', 'HTTP', 'General']}
                    className="space-y-3"
                  >
                    {groups.map(([groupName, entries]) => {
                      const description = getGroupDescription(groupName)
                      const keys = sortAttributeKeys(entries.map(([k]) => k))
                      const byKey = Object.fromEntries(entries)

                      return (
                        <AccordionItem
                          key={groupName}
                          value={groupName}
                          className="border border-brand-main-500 rounded-lg px-4 bg-brand-main-600/10"
                        >
                          <AccordionTrigger className="hover:no-underline py-2.5">
                            <div className="flex w-full items-center gap-2">
                              <span className="font-medium text-sm text-zinc-200">
                                {groupName}
                              </span>
                              <Badge
                                variant="outline"
                                className="text-[10px] py-0 px-1.5 bg-brand-main-600/20 text-white/50 border-brand-main-500"
                              >
                                {entries.length}
                              </Badge>
                              {description && (
                                <span className="truncate text-xs text-white/35">
                                  {description}
                                </span>
                              )}
                            </div>
                          </AccordionTrigger>
                          <AccordionContent>
                            <div className="space-y-0 pb-1">
                              {keys.map((key) => (
                                <AttributeDisplay
                                  key={key}
                                  attrKey={key}
                                  value={byKey[key]}
                                />
                              ))}
                            </div>
                          </AccordionContent>
                        </AccordionItem>
                      )
                    })}
                  </Accordion>
                )
              })()}
            </div>
          </TabsContent>

          <TabsContent value="events" className="m-0 pb-6 h-full overflow-auto">
            <div className="px-4">
              {guardrails.checks.length > 0 && (
                <GuardrailSummaryPanel guardrails={guardrails} />
              )}
              {events.length > 0 ? (
                <div className="relative space-y-2 pt-1">
                  {/* Continuous rail behind the nodes. */}
                  <span
                    aria-hidden
                    className="absolute left-[12px] top-4 bottom-3 w-px bg-brand-main-500/50"
                  />
                  {events.map((event, i) => (
                    <SpanEventRow
                      key={i}
                      event={event}
                      spanStart={span.timestamp}
                    />
                  ))}
                </div>
              ) : (
                <div className="flex h-40 flex-col items-center justify-center gap-2.5">
                  <div className="flex size-11 items-center justify-center rounded-xl border border-brand-main-500 bg-brand-main-600/20">
                    <Activity className="size-5 text-white/25" />
                  </div>
                  <span className="text-xs text-white/40">No events on this span</span>
                </div>
              )}
            </div>
          </TabsContent>

          <TabsContent
            value="metrics"
            className="m-0 pb-6 h-full overflow-auto"
          >
            <div className="px-4">
              <div className="grid gap-4">
                {/* LLM Metrics (P1.1) */}
                {groupedAttributes.llm &&
                  Object.keys(groupedAttributes.llm).length > 0 && (
                    <MetricsCard
                      title="LLM Metrics"
                      icon={Activity}
                      metrics={groupedAttributes.llm}
                    />
                  )}
                {/* Streaming Metrics (P1.3) */}
                <StreamingMetricsCard span={span} />
                {/* Cache Metrics (P1.1) */}
                {groupedAttributes.cache &&
                  Object.keys(groupedAttributes.cache).length > 0 && (
                    <MetricsCard
                      title="Cache Metrics"
                      icon={Database}
                      metrics={groupedAttributes.cache}
                    />
                  )}
                {groupedAttributes.performance &&
                  Object.keys(groupedAttributes.performance).length > 0 && (
                    <MetricsCard
                      title="Performance Metrics"
                      icon={Zap}
                      metrics={groupedAttributes.performance}
                    />
                  )}
                {groupedAttributes.cost &&
                  Object.keys(groupedAttributes.cost).length > 0 && (
                    <MetricsCard
                      title="Cost Metrics"
                      icon={DollarSign}
                      metrics={groupedAttributes.cost}
                    />
                  )}
                {groupedAttributes.business &&
                  Object.keys(groupedAttributes.business).length > 0 && (
                    <MetricsCard
                      title="Business Metrics"
                      icon={DollarSign}
                      metrics={groupedAttributes.business}
                    />
                  )}
                {groupedAttributes.validation &&
                  Object.keys(groupedAttributes.validation).length > 0 && (
                    <MetricsCard
                      title="Validation Metrics"
                      icon={Shield}
                      metrics={groupedAttributes.validation}
                    />
                  )}
                {/* Empty state when no metrics exist */}
                {Object.entries(groupedAttributes).every(
                  ([_, v]) => Object.keys(v).length === 0,
                ) && (
                    <div className="flex flex-col items-center justify-center h-32 text-zinc-500 gap-2">
                      <Activity className="size-8 opacity-20" />
                      <span className="text-xs">
                        No metrics recorded for this span
                      </span>
                    </div>
                  )}
              </div>
            </div>
          </TabsContent>

          <TabsContent
            value="resources"
            className="m-0 pb-6 h-full overflow-auto"
          >
            <div className="px-4 space-y-4">
              {/* Span Identity */}
              <div className="bg-brand-main-600/10 rounded-lg p-4 border border-brand-main-500">
                <h4 className="text-xs font-medium text-zinc-400 mb-3">
                  Span Identity
                </h4>
                <AttributeRow label="Span ID" value={span.spanId} />
                <AttributeRow
                  label="Parent Span ID"
                  value={span.parentSpanId || '—'}
                />
                <AttributeRow label="Service Name" value={span.serviceName} />
                <AttributeRow label="Span Kind" value={span.spanKind} />
              </div>
              {/* Resource Attributes */}
              {Object.keys(span.resourceAttributes || {}).length > 0 && (
                <div className="bg-brand-main-600/10 rounded-lg p-4 border border-brand-main-500">
                  <h4 className="text-xs font-medium text-zinc-400 mb-3">
                    Resource Attributes
                  </h4>
                  {Object.entries(span.resourceAttributes || {}).map(
                    ([key, value]) => (
                      <AttributeRow
                        key={key}
                        label={key}
                        value={safeToString(value)}
                      />
                    ),
                  )}
                </div>
              )}
            </div>
          </TabsContent>
        </div>
      </Tabs>
    </div>
  )
}

export function TraceOverview({ selectedSpan, allSpans }: TraceOverviewProps) {
  if (selectedSpan) {
    return <SpanDetailView key={selectedSpan.spanId} span={selectedSpan} />
  }

  // When no span is selected, show the trace execution summary
  // We need to filter spans to find the relevant ones for the summary if needed,
  // but TraceExecutionSummary handles extraction from the full list.
  return <TraceExecutionSummary spans={allSpans || []} />
}
