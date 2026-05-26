import { useMemo, useState } from 'react'
import {
  Copy,
  RotateCcw,
  Share2,
  ThumbsDown,
  ThumbsUp,
  Link as LinkIcon,
  Paperclip,
  Download,
  MessageCircleQuestion,
  Clock,
  Info,
} from 'lucide-react'
import type { AgentSessionTurn } from '@/server/agents'
import { safeBigIntToNumber } from '@/utils/trace-formatters'
import { ToolCallCard, SANDBOX_TOOLS } from './tool-call-card'
import { AgentMarkdown } from './agent-markdown'
import { MentionText } from './mention-text'
import type { ToolResultCacheEntry } from './session-timeline'
import { ui } from '@everstacklabs/ui'

const IMAGE_EXTENSIONS = /\.(png|jpe?g|gif|webp|svg|bmp|ico)(\?|$)/i

interface ToolCall {
  id: string
  type: string
  function: {
    name: string
    arguments: string
  }
  /** Persisted result fields (enriched by backend checkpoint) */
  result?: string
  success?: boolean
  duration_ms?: number
  sandbox_parent_duration_ms?: number
  sequence?: number
  order?: number
  index?: number
  position?: number
  created_at?: string | number
  createdAt?: string | number
  started_at?: string | number
  startedAt?: string | number
  timestamp?: string | number
}

interface TurnCardProps {
  turn: AgentSessionTurn
  agentId?: string
  sessionId?: string
  /** Cached tool results from streaming events so execution output survives turn persistence */
  toolResultsCache?: Record<string, ToolResultCacheEntry>
  /** When true, sandbox tool calls are hidden from inline rendering (shown in the sandbox sheet instead) */
  hideSandboxTools?: boolean
  /** Tool call rendering mode. summary collapses calls behind a compact header. */
  toolCallView?: 'full' | 'summary'
  /** In summary mode, show only failed calls until expanded. */
  showFailedToolCallsOnly?: boolean
  onCopy?: (turn: AgentSessionTurn) => void
  onRetry?: (turn: AgentSessionTurn) => void
  onShare?: (turn: AgentSessionTurn) => void
  onFeedback?: (turnId: string, value: 'up' | 'down') => void
  feedbackValue?: 'up' | 'down' | null
  disableActions?: boolean
  /** Model that processed this turn (from stream events) */
  model?: string
}

function formatToolBreakdown(toolNames: string[]): string {
  if (toolNames.length === 0) return ''
  const counts = new Map<string, number>()
  for (const name of toolNames) {
    const normalizedName =
      typeof name === 'string' ? name : String(name ?? 'unknown')
    counts.set(normalizedName, (counts.get(normalizedName) ?? 0) + 1)
  }
  const entries = Array.from(counts.entries()).sort((a, b) => {
    if (b[1] !== a[1]) return b[1] - a[1]
    return String(a[0] ?? '').localeCompare(String(b[0] ?? ''))
  })
  const top = entries.slice(0, 3).map(([name, count]) => `${name} x${count}`)
  const extra = entries.length - top.length
  return extra > 0 ? `${top.join(', ')} +${extra} more` : top.join(', ')
}

const { Tooltip } = ui

export interface ParsedAttachment {
  name: string
  url: string
  isImage: boolean
}

export function parseAttachedFiles(userInput: string): {
  message: string
  attachments: ParsedAttachment[]
} {
  const marker = 'Attached files:\n'
  const idx = userInput.indexOf(marker)
  if (idx === -1) return { message: userInput, attachments: [] }

  const message = userInput.slice(0, idx).trimEnd()
  const block = userInput.slice(idx + marker.length)
  const attachments: ParsedAttachment[] = []
  const re = /\[([^\]]+)\]\(([^)]+)\)/g
  let m: RegExpExecArray | null
  while ((m = re.exec(block)) !== null) {
    const name = m[1]
    const url = m[2]
    attachments.push({
      name,
      url,
      isImage: IMAGE_EXTENSIONS.test(url) || IMAGE_EXTENSIONS.test(name),
    })
  }
  return { message, attachments }
}

export function AttachedFilesPreview({
  attachments,
}: {
  attachments: ParsedAttachment[]
}) {
  if (attachments.length === 0) return null
  const images = attachments.filter((a) => a.isImage)
  const files = attachments.filter((a) => !a.isImage)
  return (
    <div className="mt-2 space-y-2">
      {images.length > 0 && (
        <div className="flex flex-wrap gap-2">
          {images.map((att) => (
            <a
              key={att.url}
              href={att.url}
              target="_blank"
              rel="noopener noreferrer"
              className="block group relative rounded-lg overflow-hidden border border-brand-secondary-500/20 hover:border-brand-secondary-400/40 transition-colors"
            >
              <img
                src={att.url}
                alt={att.name}
                className="max-w-[240px] max-h-[180px] object-contain rounded-lg"
                loading="lazy"
              />
              <div className="absolute bottom-0 inset-x-0 bg-gradient-to-t from-black/60 to-transparent px-2 py-1 opacity-0 group-hover:opacity-100 transition-opacity">
                <span className="text-[10px] text-white/80 truncate block">
                  {att.name}
                </span>
              </div>
            </a>
          ))}
        </div>
      )}
      {files.length > 0 && (
        <div className="flex flex-wrap gap-1.5">
          {files.map((att) => (
            <a
              key={att.url}
              href={att.url}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1.5 rounded-md bg-brand-secondary-600/10 border border-brand-secondary-500/20 px-2.5 py-1 text-xs text-brand-secondary-300 hover:bg-brand-secondary-600/20 hover:border-brand-secondary-400/30 transition-colors"
            >
              <Paperclip className="w-3 h-3 text-brand-secondary-400/60" />
              <span className="truncate max-w-[160px]">{att.name}</span>
              <Download className="w-3 h-3 text-brand-secondary-400/40" />
            </a>
          ))}
        </div>
      )}
    </div>
  )
}

function parseSearchSources(
  text: string,
): Array<{ title: string; url: string; description: string }> {
  const sources: Array<{ title: string; url: string; description: string }> = []
  const re =
    /\d+\.\s+\*\*(.+?)\*\*\s+\((\S+?)\)\n\s+(.+?)(?=\n\n|\n\d+\.|\s*$)/gs
  let m: RegExpExecArray | null
  while ((m = re.exec(text)) !== null) {
    sources.push({ title: m[1], url: m[2], description: m[3].trim() })
  }
  return sources
}

function normalizeUrl(raw: string): string {
  return raw.replace(/[),.;!?]+$/g, '')
}

function extractLinksFromMarkdown(text: string): string[] {
  const urls = new Set<string>()
  const markdownLink = /\[[^\]]*\]\((https?:\/\/[^)\s]+)\)/g
  const bareUrl = /https?:\/\/[^)\s]+/g
  let match: RegExpExecArray | null
  while ((match = markdownLink.exec(text)) !== null) {
    urls.add(normalizeUrl(match[1]))
  }
  while ((match = bareUrl.exec(text)) !== null) {
    urls.add(normalizeUrl(match[0]))
  }
  return Array.from(urls)
}

function extractDomain(url: string): string {
  try {
    return new URL(url).hostname.replace(/^www\./, '')
  } catch {
    return url
  }
}

function parseSortableTime(value: unknown): number | null {
  if (typeof value === 'number' && Number.isFinite(value)) return value
  if (typeof value === 'string' && value.trim()) {
    const asNum = Number(value)
    if (Number.isFinite(asNum)) return asNum
    const asDate = Date.parse(value)
    if (!Number.isNaN(asDate)) return asDate
  }
  return null
}

function getToolCallSequence(toolCall: ToolCall): number | null {
  const candidates = [
    toolCall.sequence,
    toolCall.order,
    toolCall.index,
    toolCall.position,
  ]
  return null
}

function getToolCallTimestamp(toolCall: ToolCall): number | null {
  const candidates = [
    toolCall.started_at,
    toolCall.startedAt,
    toolCall.created_at,
    toolCall.createdAt,
    toolCall.timestamp,
  ]
  return null
}

function getToolCallIdOrder(toolCall: ToolCall): number | null {
  const id = String(toolCall.id ?? '').trim()
  if (!id) return null
  const match = id.match(/(\d+)(?!.*\d)/)
  if (!match) return null
  const numeric = Number(match[1])
  return Number.isFinite(numeric) ? numeric : null
}

export function TurnCard({
  turn,
  agentId,
  sessionId,
  toolResultsCache,
  hideSandboxTools,
  toolCallView = 'full',
  showFailedToolCallsOnly = false,
  onCopy,
  onRetry,
  onShare,
  onFeedback,
  feedbackValue = null,
  disableActions = false,
  model,
}: TurnCardProps) {
  const [toolCallDetailsOverride, setToolCallDetailsOverride] = useState<
    'auto' | 'open' | 'closed'
  >('auto')

  const toolCalls = useMemo<ToolCall[]>(() => {
    if (!turn.toolCalls) return []
    try {
      const parsed = JSON.parse(turn.toolCalls)
      const rawCalls = Array.isArray(parsed)
        ? parsed
        : parsed && typeof parsed === 'object'
          ? Object.values(parsed)
          : []

      return rawCalls
        .filter((tc): tc is ToolCall => !!tc && typeof tc === 'object')
        .map((tc, originalIndex) => ({ ...tc, __originalIndex: originalIndex }))
        .sort((a, b) => {
          const seqA = getToolCallSequence(a)
          const seqB = getToolCallSequence(b)
          if (seqA != null && seqB != null && seqA !== seqB) return seqA - seqB
          if (seqA != null && seqB == null) return -1
          if (seqA == null && seqB != null) return 1

          const tsA = getToolCallTimestamp(a)
          const tsB = getToolCallTimestamp(b)
          if (tsA != null && tsB != null && tsA !== tsB) return tsA - tsB
          if (tsA != null && tsB == null) return -1
          if (tsA == null && tsB != null) return 1

          const idA = getToolCallIdOrder(a)
          const idB = getToolCallIdOrder(b)
          if (idA != null && idB != null && idA !== idB) return idA - idB
          if (idA != null && idB == null) return -1
          if (idA == null && idB != null) return 1

          return a.__originalIndex - b.__originalIndex
        })
        .map(({ __originalIndex: _, ...tc }) => tc)
    } catch {
      return []
    }
  }, [turn.toolCalls])

  const visibleToolCalls = useMemo(() => {
    let filtered = toolCalls
    if (hideSandboxTools)
      filtered = filtered.filter((tc) => !SANDBOX_TOOLS.has(tc.function.name))
    // Exclude ask_user calls — they are rendered as HITL exchanges below
    filtered = filtered.filter((tc) => tc.function.name !== 'ask_user')
    return filtered
  }, [toolCalls, hideSandboxTools])

  // Extract ask_user tool calls as HITL exchanges
  const hitlExchanges = useMemo(() => {
    return toolCalls
      .filter((tc) => tc.function.name === 'ask_user')
      .map((tc) => {
        let question = ''
        try {
          const args = JSON.parse(tc.function.arguments)
          question = args.question || args.prompt || args.message || ''
        } catch {
          question = tc.function.arguments || ''
        }
        const cached = toolResultsCache?.[tc.id]
        const response = tc.result ?? cached?.toolResult ?? ''
        const success = tc.success ?? cached?.toolSuccess
        return { id: tc.id, question, response, cancelled: success === false }
      })
  }, [toolCalls, toolResultsCache])
  const failedToolCalls = useMemo(
    () =>
      visibleToolCalls.filter(
        (tc) =>
          (tc.success ?? toolResultsCache?.[tc.id]?.toolSuccess) === false,
      ),
    [toolResultsCache, visibleToolCalls],
  )
  const useSummaryView = toolCallView === 'summary'
  const autoExpandSummary = failedToolCalls.length > 0
  const showToolDetails =
    !useSummaryView ||
    toolCallDetailsOverride === 'open' ||
    (toolCallDetailsOverride === 'auto' && autoExpandSummary)
  const detailedToolCalls = useMemo(() => {
    if (!useSummaryView) return visibleToolCalls
    if (!showToolDetails) return []
    // In summary mode, keep failure-driven auto expansion compact by showing
    // only failed tools unless the user explicitly opens full details.
    if (showFailedToolCallsOnly && toolCallDetailsOverride !== 'open') {
      return failedToolCalls
    }
    return visibleToolCalls
  }, [
    failedToolCalls,
    showFailedToolCallsOnly,
    showToolDetails,
    toolCallDetailsOverride,
    useSummaryView,
    visibleToolCalls,
  ])
  const toolBreakdown = useMemo(
    () => formatToolBreakdown(visibleToolCalls.map((tc) => tc.function.name)),
    [visibleToolCalls],
  )

  const sources = useMemo(() => {
    const collected: Array<{
      title: string
      url: string
      description: string
    }> = []
    for (const tc of visibleToolCalls) {
      if (tc.function.name !== 'web_search') continue
      const cached = toolResultsCache?.[tc.id]
      const toolResult = tc.result ?? cached?.toolResult
      if (!toolResult) continue
      collected.push(...parseSearchSources(toolResult))
    }
    const byUrl = new Map<
      string,
      { title: string; url: string; description: string }
    >()
    for (const src of collected) {
      if (!byUrl.has(src.url)) byUrl.set(src.url, src)
    }
    return Array.from(byUrl.values())
  }, [toolResultsCache, visibleToolCalls])

  const linkEmbeds = useMemo(() => {
    if (!turn.assistantOutput) return []
    const links = extractLinksFromMarkdown(turn.assistantOutput)
    if (sources.length === 0) return links
    const sourceUrls = new Set(sources.map((src) => src.url))
    return links.filter((url) => !sourceUrls.has(url))
  }, [sources, turn.assistantOutput])

  const latencyMs =
    typeof turn.latencyMs === 'bigint'
      ? safeBigIntToNumber(turn.latencyMs)
      : Number(turn.latencyMs)

  const { message: userMessage, attachments: userAttachments } = useMemo(
    () =>
      turn.userInput
        ? parseAttachedFiles(turn.userInput)
        : { message: '', attachments: [] },
    [turn.userInput],
  )

  return (
    <div className="space-y-2">
      {/* User message */}
      {turn.userInput && (
        <div className="flex justify-end">
          <div className="max-w-[80%] rounded-md text-brand-secondary-500 bg-brand-secondary-600/20 px-4 pt-1.5 pb-2">
            {userMessage && (
              <MentionText className="text-sm text-brand-secondary-200 whitespace-pre-wrap">
                {userMessage}
              </MentionText>
            )}
            <AttachedFilesPreview attachments={userAttachments} />
          </div>
        </div>
      )}

      {/* Tool calls */}
      {visibleToolCalls.length > 0 && (
        <div className="space-y-1.5 mb-4">
          {useSummaryView && (
            <div
              onClick={() =>
                setToolCallDetailsOverride(showToolDetails ? 'closed' : 'open')
              }
              className="flex cursor-pointer items-center gap-2 rounded px-3 py-2 border border-brand-secondary-600/30 bg-brand-main-900/40"
            >
              <span className="text-xs text-white/70">
                Used {visibleToolCalls.length} tool
                {visibleToolCalls.length === 1 ? '' : 's'}
                {toolBreakdown && (
                  <span className="text-white/45"> ({toolBreakdown})</span>
                )}
                {failedToolCalls.length > 0 && (
                  <span className="text-red-400">
                    {' '}
                    ({failedToolCalls.length} failed)
                  </span>
                )}
              </span>
              <button
                type="button"
                className="ml-auto text-[11px] text-brand-secondary-300 hover:text-cyan-200 transition-colors"
              >
                {showToolDetails ? 'Hide details' : 'Debug details'}
              </button>
            </div>
          )}
          {showToolDetails &&
            detailedToolCalls.map((tc) => {
              const cached = toolResultsCache?.[tc.id]
              // Prefer persisted result fields from enriched JSON, fall back to in-memory cache
              const toolResult = tc.result ?? cached?.toolResult
              const toolSuccess = tc.success ?? cached?.toolSuccess
              const toolDurationMs = tc.duration_ms ?? cached?.toolDurationMs
              const isSandbox = SANDBOX_TOOLS.has(tc.function.name)
              return (
                <ToolCallCard
                  key={tc.id}
                  toolCallId={tc.id}
                  toolName={tc.function.name}
                  agentId={agentId}
                  toolArgs={tc.function.arguments}
                  toolResult={toolResult}
                  toolSuccess={toolSuccess}
                  toolDurationMs={toolDurationMs}
                  status={toolSuccess === false ? 'failed' : 'done'}
                  {...(isSandbox
                    ? {
                        sandboxId: cached?.sandboxId,
                        sandboxExitCode: cached?.sandboxExitCode,
                        sandboxDurationMs: cached?.sandboxDurationMs,
                        sandboxParentDurationMs:
                          tc.sandbox_parent_duration_ms ??
                          cached?.sandboxParentDurationMs,
                        ...(sessionId ? { sessionId } : {}),
                      }
                    : {})}
                />
              )
            })}
        </div>
      )}

      {/* HITL exchanges (ask_user tool calls rendered as question + answer).
                Only shown when the turn has no assistantOutput yet — once the agent
                produces output, it already reflects the HITL response. */}
      {!turn.assistantOutput &&
        hitlExchanges.map((hitl) => (
          <div key={hitl.id} className="space-y-2">
            <div className="flex items-start gap-2.5 rounded px-3 py-2.5 border border-brand-secondary-500/20 bg-brand-secondary-500/5">
              <MessageCircleQuestion className="w-4 h-4 text-brand-secondary-400 shrink-0 mt-0.5" />
              <div className="text-sm text-white/80">{hitl.question}</div>
            </div>
            {hitl.cancelled ? (
              <div className="flex items-start gap-2.5 rounded px-3 py-2.5 border border-yellow-500/20 bg-yellow-500/5">
                <Clock className="w-4 h-4 text-yellow-400 shrink-0 mt-0.5" />
                <div className="text-xs text-yellow-400/70">
                  No response received
                </div>
              </div>
            ) : hitl.response ? (
              <div className="flex justify-end">
                <div className="max-w-[80%] rounded-2xl bg-brand-secondary-700/15 px-4 py-3">
                  <MentionText className="text-sm text-white/90 whitespace-pre-wrap">
                    {hitl.response}
                  </MentionText>
                </div>
              </div>
            ) : null}
          </div>
        ))}

      {/* Assistant message */}
      {turn.assistantOutput && (
        <div className="min-w-0">
          <div className="group/turn relative w-full py-3 pr-20 text-sm text-white/90">
            <AgentMarkdown variant="chat">{turn.assistantOutput}</AgentMarkdown>
            {(onCopy || onRetry || onShare || onFeedback) && (
              <div className="absolute right-0 top-2 z-10 inline-flex items-center gap-1 rounded border border-brand-main-500 bg-brand-main-900/85 px-1 py-0.5 backdrop-blur-sm opacity-100 transition-opacity md:opacity-0 md:pointer-events-none md:group-hover/turn:opacity-100 md:group-hover/turn:pointer-events-auto md:group-focus-within/turn:opacity-100 md:group-focus-within/turn:pointer-events-auto">
                {onCopy && (
                  <Tooltip content="Copy response" side="top">
                    <button
                      type="button"
                      onClick={() => onCopy(turn)}
                      disabled={disableActions}
                      className="inline-flex items-center justify-center w-6 h-6 rounded text-white/40 hover:text-white/80 hover:bg-brand-main-800/60 transition-colors disabled:opacity-40"
                    >
                      <Copy className="w-3 h-3" />
                    </button>
                  </Tooltip>
                )}
                {onRetry && (
                  <Tooltip content="Retry" side="top">
                    <button
                      type="button"
                      onClick={() => onRetry(turn)}
                      disabled={disableActions || !turn.userInput}
                      className="inline-flex items-center justify-center w-6 h-6 rounded text-white/40 hover:text-white/80 hover:bg-brand-main-800/60 transition-colors disabled:opacity-40"
                    >
                      <RotateCcw className="w-3 h-3" />
                    </button>
                  </Tooltip>
                )}
                {onShare && (
                  <Tooltip content="Share" side="top">
                    <button
                      type="button"
                      onClick={() => onShare(turn)}
                      disabled={disableActions}
                      className="inline-flex items-center justify-center w-6 h-6 rounded text-white/40 hover:text-white/80 hover:bg-brand-main-800/60 transition-colors disabled:opacity-40"
                    >
                      <Share2 className="w-3 h-3" />
                    </button>
                  </Tooltip>
                )}
                {onFeedback && (
                  <div className="inline-flex items-center gap-0.5 rounded">
                    <Tooltip content="Helpful" side="top">
                      <button
                        type="button"
                        onClick={() => onFeedback(turn.id, 'up')}
                        disabled={disableActions}
                        className={`inline-flex items-center justify-center w-6 h-6 rounded transition-colors ${
                          feedbackValue === 'up'
                            ? 'text-green-300 bg-green-500/10'
                            : 'text-white/40 hover:text-white/80 hover:bg-brand-main-800/60'
                        }`}
                      >
                        <ThumbsUp className="w-3 h-3" />
                      </button>
                    </Tooltip>
                    <Tooltip content="Not helpful" side="top">
                      <button
                        type="button"
                        onClick={() => onFeedback(turn.id, 'down')}
                        disabled={disableActions}
                        className={`inline-flex items-center justify-center w-6 h-6 rounded transition-colors ${
                          feedbackValue === 'down'
                            ? 'text-red-300 bg-red-500/10'
                            : 'text-white/40 hover:text-white/80 hover:bg-brand-main-800/60'
                        }`}
                      >
                        <ThumbsDown className="w-3 h-3" />
                      </button>
                    </Tooltip>
                  </div>
                )}
                {turn.totalTokens > 0 && (() => {
                  const cacheRead = turn.cacheReadInputTokens ?? 0
                  const cacheWrite = turn.cacheWriteInputTokens ?? 0
                  const fresh = Math.max(turn.promptTokens - cacheRead - cacheWrite, 0)
                  const hasCacheBreakdown = cacheRead > 0 || cacheWrite > 0
                  return (
                    <Tooltip
                      side="top"
                      delayDuration={150}
                      content={
                        <div className="w-72 p-3 text-xs text-white space-y-2">
                          <div className="flex items-center justify-between gap-3">
                            <span className="font-medium">Token usage</span>
                            <span className="font-mono tabular-nums text-white/60">
                              Turn {turn.turnNumber}
                            </span>
                          </div>
                          <div className="space-y-1">
                            <div className="flex justify-between text-white/70">
                              <span>Prompt</span>
                              <span className="font-mono tabular-nums text-white">
                                {turn.promptTokens.toLocaleString()}
                              </span>
                            </div>
                            {hasCacheBreakdown && (
                              <>
                                <div className="flex justify-between pl-3 text-white/55">
                                  <span>· Fresh</span>
                                  <span className="font-mono tabular-nums text-white/85">
                                    {fresh.toLocaleString()}
                                  </span>
                                </div>
                                {cacheRead > 0 && (
                                  <div className="flex justify-between pl-3 text-white/55">
                                    <span>· Cache read</span>
                                    <span className="font-mono tabular-nums text-white/85">
                                      {cacheRead.toLocaleString()}
                                    </span>
                                  </div>
                                )}
                                {cacheWrite > 0 && (
                                  <div className="flex justify-between pl-3 text-white/55">
                                    <span>· Cache write</span>
                                    <span className="font-mono tabular-nums text-white/85">
                                      {cacheWrite.toLocaleString()}
                                    </span>
                                  </div>
                                )}
                              </>
                            )}
                            <div className="flex justify-between text-white/70">
                              <span>Completion</span>
                              <span className="font-mono tabular-nums text-white">
                                {turn.completionTokens.toLocaleString()}
                              </span>
                            </div>
                            <div className="flex justify-between border-t border-white/10 pt-1 text-white/70">
                              <span>Total</span>
                              <span className="font-mono tabular-nums text-white">
                                {turn.totalTokens.toLocaleString()}
                              </span>
                            </div>
                          </div>
                          <div className="border-t border-white/10 pt-2 text-[10px] text-white/40 leading-relaxed">
                            {hasCacheBreakdown
                              ? 'Cache reads are billed at ~10% the fresh rate; cache writes at ~125% (Anthropic). The context-window indicator counts all three as occupancy.'
                              : 'Prompt tokens include the full conversation history sent to the model on this turn, so they grow with each turn. The context window indicator shows the most recent prompt size.'}
                          </div>
                        </div>
                      }
                    >
                      <button
                        type="button"
                        className="inline-flex items-center justify-center w-6 h-6 rounded text-white/40 hover:text-white/80 hover:bg-brand-main-800/60 transition-colors"
                        aria-label="Token usage breakdown"
                      >
                        <Info className="w-3 h-3" />
                      </button>
                    </Tooltip>
                  )
                })()}
              </div>
            )}
          </div>
          {sources.length > 0 && (
            <div className="mt-3">
              <div className="flex items-center gap-2 text-[10px] uppercase tracking-wider text-white/30 mb-2">
                Sources
              </div>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                {sources.map((src, i) => {
                  const domain = extractDomain(src.url)
                  return (
                    <a
                      key={`${src.url}-${i}`}
                      href={src.url}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="rounded bg-brand-main-800/40 border border-brand-main-700/30 hover:border-blue-500/30 hover:bg-brand-main-800/60 transition-colors p-2.5"
                    >
                      <div className="flex items-center gap-2 mb-1.5 min-w-0">
                        <img
                          src={`https://www.google.com/s2/favicons?domain=${domain}&sz=32`}
                          alt=""
                          className="w-3.5 h-3.5 rounded-sm shrink-0"
                          loading="lazy"
                        />
                        <span className="text-[9px] text-white/30 truncate">
                          {domain}
                        </span>
                      </div>
                      <div className="text-[11px] text-white/80 font-medium leading-tight line-clamp-2">
                        {src.title}
                      </div>
                      <div className="text-[10px] text-white/40 leading-tight mt-1 line-clamp-2">
                        {src.description}
                      </div>
                    </a>
                  )
                })}
              </div>
            </div>
          )}
          {linkEmbeds.length > 0 && (
            <div className="mt-3">
              <div className="flex items-center gap-2 text-[10px] uppercase tracking-wider text-white/30 mb-2">
                Links
              </div>
              <div className="flex flex-wrap gap-2">
                {linkEmbeds.map((url) => (
                  <a
                    key={url}
                    href={url}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="inline-flex items-center gap-2 rounded-full border border-brand-main-700/40 bg-brand-main-900/40 px-3 py-1.5 text-[11px] text-white/70 hover:text-white/90 hover:border-brand-secondary-500/40 transition-colors"
                  >
                    <LinkIcon className="w-3 h-3 text-white/40" />
                    <span className="max-w-[220px] truncate">
                      {extractDomain(url)}
                    </span>
                  </a>
                ))}
              </div>
            </div>
          )}
        </div>
      )}

      {/* Error */}
      {turn.error && (
        <div className="rounded-xl bg-red-500/10 px-4 py-3 text-sm text-red-400 border border-red-500/15">
          {turn.error}
        </div>
      )}

      {/* Subtle turn metadata */}
      <div className="flex items-center gap-2 text-[10px] text-white/20 select-none">
        <span>Turn {turn.turnNumber}</span>
        {model && (
          <>
            <span className="text-white/10">·</span>
            <span>{model}</span>
          </>
        )}
        {latencyMs > 0 && (
          <>
            <span className="text-white/10">·</span>
            <span>{latencyMs}ms</span>
          </>
        )}
      </div>
    </div>
  )
}
