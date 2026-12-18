/**
 * Chat-shaped payloads (system / user / assistant / tool messages, tool calls,
 * images, audio, JSON parts and reasoning) rendered as a list of messages.
 * It sits inside an Input or Output section; each message has a left accent,
 * role icon and label in the role's colour from the trace colour key
 * (`trace-viz.ts`), collapse to a one-line summary, and copy.
 */
import { useEffect, useMemo, useState } from 'react'
import { replayBlock, replayMask } from '@/lib/replay-privacy'
import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { ArrowUpRight, Bot, Brain, ChevronDown, ChevronRight, CornerDownLeft, Settings, User } from 'lucide-react'
import type { Span } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { cn } from '@everstack/utils/functions/cn'

import { ToolCallCard } from '../deployments/agents/tool-call-card'
import { parseConversation, messageText, type ChatMessage, type ChatRole, type ContentPart } from '@/utils/trace-messages'
import { getAttr } from '@/utils/traces-common'
import { isSpanError } from '@/utils/span-status'
import { safeBigIntToNumber } from '@/utils/trace-formatters'
import { TONE_CLASS, kindStyle } from '@/utils/trace-kind-style'
import { finishMeaning, meaningTint, roleMeaning } from './trace-viz'
import { MARKDOWN_COMPONENTS } from './markdown-code'
import { CopyButton, PROSE } from './trace-detail-parts'
import { Chip, QuietLink, ShowAll, type FoldSignal } from './trace-detail-sections'
import { QUIET_ICON_BUTTON } from './saved-views'

// GFM (tables, strikethrough, task lists, autolinks) — bare react-markdown is
// CommonMark only. Module-level so the array reference stays stable across renders.
const REMARK_PLUGINS = [remarkGfm]

/** Roles are told apart by icon and label; their colour comes from the key. */
const ROLE_META: Record<ChatRole, { label: string; icon: typeof User }> = {
    system: { label: 'System', icon: Settings },
    developer: { label: 'Developer', icon: Settings },
    user: { label: 'User', icon: User },
    assistant: { label: 'Assistant', icon: Bot },
    tool: { label: 'Tool result', icon: CornerDownLeft },
}

const TOOL_TILE = TONE_CLASS[kindStyle('tool').tone]
const TOOL_LABEL = meaningTint.tool.text

/** Hidden finish reasons when the metrics card already names them. */
const ROUTINE_FINISH = new Set(['stop', 'end_turn'])

function ContentParts({ parts }: { parts: ContentPart[] }) {
    return (
        <div className='space-y-2'>
            {parts.map((part, i) => {
                if (part.type === 'text') {
                    return (
                        <div key={i} className={PROSE}>
                            <Markdown remarkPlugins={REMARK_PLUGINS} components={MARKDOWN_COMPONENTS}>
                                {part.text}
                            </Markdown>
                        </div>
                    )
                }
                if (part.type === 'image') {
                    return (
                        <a
                            key={i}
                            {...replayBlock}
                            href={part.url}
                            target='_blank'
                            rel='noopener noreferrer'
                            className='block w-fit overflow-hidden rounded-[7px] shadow-[0_0_0_0.5px_var(--es-edge-strong)] transition-opacity hover:opacity-90'
                        >
                            <img src={part.url} alt='message attachment' loading='lazy' className='max-h-40 max-w-full object-contain' />
                        </a>
                    )
                }
                if (part.type === 'audio') {
                    return <audio key={i} controls src={part.url} className='h-8 w-full max-w-sm' />
                }
                const json = JSON.stringify(part.value, null, 2)
                return (
                    <div key={i} className='relative rounded-[7px] bg-[var(--es-control-bg)] shadow-[inset_0_0_0_0.5px_var(--es-edge)]'>
                        <CopyButton text={json} className='absolute top-1 right-1' />
                        <pre className='max-h-72 overflow-auto px-3 py-2 pr-8 font-mono text-[12px] leading-[1.55] break-words whitespace-pre-wrap text-brand-main-100'>
                            {json}
                        </pre>
                    </div>
                )
            })}
        </div>
    )
}

/**
 * The tool span matching a tool call, so cards and results can link to it.
 * Tool spans carry observation.type=TOOL and the tool name in attributes.
 */
function findToolSpan(allSpans: Span[] | undefined, toolName?: string): Span | undefined {
    if (!allSpans?.length || !toolName) return undefined
    return allSpans.find((s) => {
        const obs = (getAttr(s, 'observation.type') || '').toUpperCase()
        if (obs !== 'TOOL') return false
        const name = getAttr(s, 'tool.name') || getAttr(s, 'gen_ai.tool.name') || s.spanName || ''
        return name === toolName || name.endsWith(toolName)
    })
}

const spanMs = (s: Span) => {
    const d = s.duration as unknown as number | bigint | undefined
    if (d == null) return 0
    return (typeof d === 'bigint' ? safeBigIntToNumber(d) : Number(d)) / 1_000_000
}

/** Collapsible reasoning / extended-thinking block, collapsed by default. */
function ReasoningBlock({ text }: { text: string }) {
    const [open, setOpen] = useState(false)
    return (
        <div className='mb-2 rounded-[7px] bg-[var(--es-control-bg)]'>
            <button
                type='button'
                onClick={() => setOpen((v) => !v)}
                aria-expanded={open}
                className='flex w-full items-center gap-1.5 px-2.5 py-1.5 text-left text-[12.5px] text-brand-main-400 outline-none hover:text-brand-main-50'
            >
                <Brain className='size-3 shrink-0' aria-hidden />
                <span>Reasoning</span>
                <span className='text-brand-main-450'>· {text.length.toLocaleString()} chars</span>
                {open ? <ChevronDown className='ml-auto size-3' aria-hidden /> : <ChevronRight className='ml-auto size-3' aria-hidden />}
            </button>
            {open && (
                <div className={cn(PROSE, 'border-t border-[var(--es-edge)] px-2.5 py-2')}>
                    <Markdown remarkPlugins={REMARK_PLUGINS} components={MARKDOWN_COMPONENTS}>
                        {text}
                    </Markdown>
                </div>
            )}
        </div>
    )
}

function compact(value: string, max = 140): string {
    const c = value.replace(/\s+/g, ' ').trim()
    return c.length > max ? `${c.slice(0, max - 1)}…` : c
}

function charCount(n: number): string {
    return n >= 1000 ? `${(n / 1000).toFixed(1)}k chars` : `${n} chars`
}

/** One line for a collapsed message: text preview plus counts of the rest. */
function messageSummary(msg: ChatMessage): { text: string; extra: string } {
    const text = messageText(msg)
    const pieces: string[] = []
    if (text) pieces.push(charCount(text.length))
    if (msg.reasoning) pieces.push(`${msg.reasoning.length.toLocaleString()} reasoning chars`)
    if (msg.toolCalls?.length) pieces.push(`${msg.toolCalls.length} tool call${msg.toolCalls.length === 1 ? '' : 's'}`)
    const images = msg.content.filter((p) => p.type === 'image').length
    if (images) pieces.push(`${images} image${images === 1 ? '' : 's'}`)
    const audio = msg.content.filter((p) => p.type === 'audio').length
    if (audio) pieces.push(`${audio} audio`)
    const json = msg.content.filter((p) => p.type === 'json').length
    if (json) pieces.push(`${json} JSON block${json === 1 ? '' : 's'}`)
    return { text: compact(text), extra: pieces.join(' · ') || 'No content' }
}

/** Pretty JSON when the text is JSON, else the text unchanged. */
function prettyJson(text: string): string | undefined {
    const t = text.trim()
    if (!(t.startsWith('{') || t.startsWith('['))) return undefined
    try {
        return JSON.stringify(JSON.parse(t), null, 2)
    } catch {
        return undefined
    }
}

function MessageRow({
    msg,
    isLastAssistant,
    finishShownElsewhere,
    allSpans,
    onSelectSpan,
    foldSignal,
}: {
    msg: ChatMessage
    isLastAssistant: boolean
    finishShownElsewhere: boolean
    allSpans?: Span[]
    onSelectSpan?: (spanId: string) => void
    foldSignal?: FoldSignal
}) {
    const meta = ROLE_META[msg.role] ?? ROLE_META.user
    const Icon = meta.icon
    const tint = meaningTint[roleMeaning(msg.role)]
    // The system prompt is long and rarely the question: it starts folded.
    const [open, setOpen] = useState(msg.role !== 'system')
    useEffect(() => {
        if (foldSignal) setOpen(foldSignal.open)
    }, [foldSignal])

    const text = messageText(msg)
    const isTool = msg.role === 'tool'
    const toolSpan = isTool ? findToolSpan(allSpans, msg.name) : undefined
    const empty = msg.content.length === 0 && !msg.reasoning && !msg.toolCalls?.length
    const finish =
        isLastAssistant && msg.finishReason && !(finishShownElsewhere && ROUTINE_FINISH.has(msg.finishReason))
            ? msg.finishReason
            : undefined
    const label = isTool ? (msg.name ? `${meta.label} · ${msg.name}` : meta.label) : msg.name ? `${meta.label} · ${msg.name}` : meta.label
    const summary = messageSummary(msg)
    const toolJson = isTool && msg.content.length === 1 && msg.content[0].type === 'text' ? prettyJson(text) : undefined

    return (
        <div
            data-slot='message'
            data-role={msg.role}
            className={cn(
                'relative py-2 pr-2 pl-3.5 before:absolute before:top-2.5 before:bottom-2.5 before:left-0 before:w-0.5 before:rounded-full',
                tint.rule,
            )}
        >
            {open ? (
                <div className='mb-1 flex h-5 min-w-0 items-center gap-1.5 text-[11.5px] font-medium text-brand-main-300'>
                    <Icon className={cn('size-3 shrink-0', tint.text)} aria-hidden />
                    <span className={cn('truncate', tint.text)} {...replayMask}>
                        {label}
                    </span>
                    <span className='ml-auto flex shrink-0 items-center gap-1 font-normal'>
                        {isTool && toolSpan && onSelectSpan && (
                            <QuietLink onClick={() => onSelectSpan(toolSpan.spanId)} className='text-[11.5px]'>
                                Open tool span
                                <ArrowUpRight className='size-3' aria-hidden />
                            </QuietLink>
                        )}
                        {!isTool && msg.toolCalls && msg.toolCalls.length > 0 && (
                            <span className='text-brand-main-450'>
                                {msg.toolCalls.length} tool call{msg.toolCalls.length === 1 ? '' : 's'}
                            </span>
                        )}
                        {finish && (
                            <Chip className='h-[18px]' tone={finishMeaning(finish)}>
                                {finish}
                            </Chip>
                        )}
                        {text && <CopyButton text={text} className='size-5' />}
                        <button
                            type='button'
                            aria-label='Collapse message'
                            aria-expanded
                            onClick={() => setOpen(false)}
                            className={cn(QUIET_ICON_BUTTON, 'size-5')}
                        >
                            <ChevronDown className='size-3.5' />
                        </button>
                    </span>
                </div>
            ) : (
                <button
                    type='button'
                    aria-label='Expand message'
                    aria-expanded={false}
                    onClick={() => setOpen(true)}
                    className='flex h-5 w-full min-w-0 items-center gap-1.5 text-left text-[12.5px] text-brand-main-400 outline-none hover:text-brand-main-50'
                >
                    <ChevronRight className='size-3 shrink-0' aria-hidden />
                    <Icon className={cn('size-3 shrink-0', tint.text)} aria-hidden />
                    <b className={cn('shrink-0 text-[11.5px] font-medium', tint.text)} {...replayMask}>
                        {label}
                    </b>
                    {summary.text && (
                        <span className='min-w-0 truncate text-brand-main-200' {...replayMask}>
                            {summary.text}
                        </span>
                    )}
                    <span className='shrink-0 text-brand-main-450'>· {summary.extra}</span>
                </button>
            )}

            {open && (
                <div className='min-w-0'>
                    {empty && <div className='text-[12.5px] text-brand-main-450 italic'>No content</div>}
                    {(msg.reasoning || msg.content.length > 0) && (
                        <ShowAll>
                            {msg.reasoning && <ReasoningBlock text={msg.reasoning} />}
                            {toolJson ? (
                                <pre className='font-mono text-[12px] leading-[1.55] break-words whitespace-pre-wrap text-brand-main-100'>
                                    {toolJson}
                                </pre>
                            ) : (
                                msg.content.length > 0 && <ContentParts parts={msg.content} />
                            )}
                        </ShowAll>
                    )}
                    {msg.toolCalls && msg.toolCalls.length > 0 && (
                        <div className='mt-1.5 space-y-1.5'>
                            {msg.toolCalls.map((tc, i) => {
                                const span = findToolSpan(allSpans, tc.name)
                                const argsStr = typeof tc.args === 'string' ? tc.args : JSON.stringify(tc.args ?? {})
                                return (
                                    <ToolCallCard
                                        key={tc.id || i}
                                        appearance='console'
                                        defaultOpen
                                        tileClassName={TOOL_TILE}
                                        labelClassName={TOOL_LABEL}
                                        toolCallId={tc.id}
                                        toolName={tc.name}
                                        toolArgs={argsStr}
                                        status={span ? (isSpanError(span.statusCode) ? 'failed' : 'done') : 'done'}
                                        toolSuccess={span ? !isSpanError(span.statusCode) : undefined}
                                        toolDurationMs={span ? spanMs(span) : undefined}
                                        trailing={
                                            span && onSelectSpan ? (
                                                <QuietLink onClick={() => onSelectSpan(span.spanId)}>Open span →</QuietLink>
                                            ) : undefined
                                        }
                                    />
                                )
                            })}
                        </div>
                    )}
                </div>
            )}
        </div>
    )
}

/**
 * Structured conversation view. Renders nothing when the payload is not
 * chat-shaped; callers fall back to their text/JSON renderers.
 */
export function ConversationView({
    rawData,
    allSpans,
    onSelectSpan,
    foldSignal,
    finishShownElsewhere = false,
}: {
    rawData: unknown
    allSpans?: Span[]
    onSelectSpan?: (spanId: string) => void
    /** Expand-all / collapse-all from the section header. */
    foldSignal?: FoldSignal
    /** The span's metrics card already shows the finish reason. */
    finishShownElsewhere?: boolean
}) {
    const messages = useMemo(() => parseConversation(rawData), [rawData])
    if (messages.length === 0) return null
    let lastAssistant = -1
    messages.forEach((m, i) => {
        if (m.role === 'assistant') lastAssistant = i
    })

    // Defence in depth: the trace panel is already a masked dialog, but this
    // renderer is shared, so it masks the customer content it draws itself.
    return (
        <div {...replayMask} data-slot='conversation' className='divide-y divide-[var(--es-edge)]'>
            {messages.map((msg, i) => (
                <MessageRow
                    key={i}
                    msg={msg}
                    isLastAssistant={i === lastAssistant}
                    finishShownElsewhere={finishShownElsewhere}
                    allSpans={allSpans}
                    onSelectSpan={onSelectSpan}
                    foldSignal={foldSignal}
                />
            ))}
        </div>
    )
}

/** Message count and the single role, for the section header badges. */
export function conversationShape(rawData: unknown): { count: number; role?: ChatRole } {
    const messages = parseConversation(rawData)
    const roles = new Set(messages.map((m) => m.role))
    return { count: messages.length, role: roles.size === 1 ? messages[0]?.role : undefined }
}

export { hasStructuredConversation } from '@/utils/trace-messages'
