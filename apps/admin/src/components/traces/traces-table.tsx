import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import type { CustomColumnDef } from '@everstack/proto/everstack/traces/v1/traces_service_pb'
import { Iconify, Loader2, ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'
import { formatRelativeTime } from '@everstack/utils/functions/datetime'
import { useState, useRef, useEffect } from 'react'
import { Check, AlertCircle, GitCompare, GitBranch, Layers, Zap, User, Hash, Database, Brain } from 'lucide-react'
import { Link } from '@tanstack/react-router'
import { Route } from '@/routes/observability/traces'
import { NavigationButtons } from '../common/navigation-buttons'
import { useKeyboardKeys } from '@/hooks/use-keyboard-key'
import { TraceSheet } from './trace-sheet'
import { useQuery } from '@tanstack/react-query'
import { getTrace, listCustomColumns } from '@/server/traces'
import { CUSTOM_COLUMNS_QUERY_KEY } from './custom-column-manager'
import {
    formatDuration,
    formatCost,
    formatTokensCompact,
    truncateText,
    safeJsonParse,
    safeBigIntToNumber,
} from '@/utils/trace-formatters'
import { cn } from '@everstack/utils/functions/cn'
import { ProviderDisplay } from '../providers/provider-icon'
import { capitalize } from '@everstack/utils/functions/capitalize'
import { inferProviderFromModel } from '@/utils/infer-provider-from-model'

const { Sheet, SheetHeader, SheetContent, SheetTitle, Badge, Tooltip, TooltipProvider } = ui

// Stable empty reference so the useQuery fallback does not create a new array
// each render (would churn downstream memoization). See the Zustand-selector rule.
const EMPTY_CUSTOM_COLUMNS: CustomColumnDef[] = []

// Reserved custom-column keys the backend injects for the Trace Name column:
// a coding-agent client key (for the logo) and the display name. The
// "__everstack_" prefix keeps them out of the generic custom-column renderer.
const RESERVED_CLIENT_KEY = '__everstack_client'
const RESERVED_TRACE_NAME_KEY = '__everstack_trace_name'

// Map a coding-agent client to a provider name so we reuse the provider logos:
// Claude mark for Claude Code, OpenAI for Codex, Gemini for Gemini CLI, Zhipu /
// Moonshot for GLM / Kimi, and the Cursor / GitHub Copilot brand marks.
const CLIENT_TO_PROVIDER: Record<string, string> = {
    'claude-code': 'claude',
    codex: 'openai',
    'gemini-cli': 'google',
    glm: 'zhipu',
    kimi: 'moonshot',
    cursor: 'cursor',
    'github-copilot': 'github-copilot',
}

// formatCustomColumnValue renders a resolved custom-column string per its
// declared type. Values arrive as strings in trace.customColumns.
function formatCustomColumnValue(raw: string | undefined, valueType: string): string {
    if (raw === undefined || raw === '') return '-'
    if (valueType === 'number') {
        const n = Number(raw)
        return Number.isFinite(n) ? n.toLocaleString() : raw
    }
    if (valueType === 'date') {
        const d = new Date(raw)
        return Number.isNaN(d.getTime()) ? raw : d.toLocaleString()
    }
    return raw
}

// Get method from trace input (Chat, Embeddings, Completions)
function getMethod(trace: Trace): string {
    // Check if it's an embedding based on output format
    if (trace.traceOutput) {
        const output = safeJsonParse<any>(trace.traceOutput, null)
        if (output && (output.dimension || output.magnitude || output.hash)) {
            return 'Embeddings'
        }
        if (typeof trace.traceOutput === 'string' && trace.traceOutput.includes('dim')) {
            return 'Embeddings'
        }
    }

    // Default to Chat for most LLM requests
    return 'Chat'
}

// Extract first message from input JSON
function getInputPreview(traceInput: string): string {
    if (!traceInput) return 'N/A'

    const messages = safeJsonParse<any[]>(traceInput, [])
    if (Array.isArray(messages) && messages.length > 0) {
        const firstMsg = messages[0]
        let content = firstMsg.content || ''

        // Handle content being an object or array
        if (typeof content === 'object' && content !== null) {
            if (Array.isArray(content)) {
                // Handle array of content blocks
                content = content.map(block => block.text || block.content || JSON.stringify(block)).join(' ')
            } else {
                // Handle single content object
                content = content.text || content.content || JSON.stringify(content)
            }
        }

        return truncateText(String(content), 100)
    }
    return truncateText(traceInput, 100)
}

// Extract first choice from output JSON (handles both chat and embedding outputs)
function getOutputPreview(traceOutput: string, isEmbedding: boolean = false): string {
    if (!traceOutput) return 'N/A'

    // If this is a pre-formatted embedding summary string, display it directly
    if (isEmbedding || traceOutput.includes('dim') || traceOutput.includes('Embedding')) {
        // Check if it's already a formatted string like "[1536 dim, ‖v‖=1.00, hash:abc123]"
        if (traceOutput.startsWith('[') && traceOutput.includes('dim')) {
            return truncateText(traceOutput, 100)
        }
    }

    const parsed = safeJsonParse<any>(traceOutput, null)
    if (parsed) {
        // Check if this is an embedding output (has dimension/magnitude/hash)
        if (parsed.dimension || parsed.magnitude || parsed.hash) {
            const dim = parsed.dimension || 'N/A'
            const mag = typeof parsed.magnitude === 'number' ? parsed.magnitude.toFixed(2) : parsed.magnitude || 'N/A'
            const hash = parsed.hash ? parsed.hash.slice(0, 8) : ''
            return `[${dim} dim, ‖v‖=${mag}${hash ? `, #${hash}` : ''}]`
        }

        // Handle chat completion output
        if (Array.isArray(parsed) && parsed.length > 0) {
            const firstChoice = parsed[0]
            let content = firstChoice.message?.content || firstChoice.text || ''

            // Handle content being an object (e.g., {type: "text", text: "..."})
            if (typeof content === 'object' && content !== null) {
                if (Array.isArray(content)) {
                    // Handle array of content blocks
                    content = content.map(block => block.text || block.content || JSON.stringify(block)).join(' ')
                } else {
                    // Handle single content object
                    content = content.text || content.content || JSON.stringify(content)
                }
            }

            return truncateText(String(content), 100)
        }
    }
    return truncateText(traceOutput, 100)
}

export const TracesTable = ({
    pageTraces,
    isLoading,
    selectedTraceId: selectedTraceIdProp,
    hasInstanceData,
    isLiveMode,
    fetchNextPage,
    isFetchingMore,
    error,
}: {
    pageTraces: Trace[],
    isLoading?: boolean,
    isLiveMode?: boolean,
    selectedTraceId?: string,
    hasInstanceData?: boolean,
    fetchNextPage?: () => void,
    hasMore?: boolean,
    isFetchingMore?: boolean,
    error?: Error | null,
}) => {
    const navigate = Route.useNavigate()
    const selectedTraceId = selectedTraceIdProp || null
    const isExpanded = !!selectedTraceId
    const [isCopied, setIsCopied] = useState(false)

    // Selection state for checkboxes
    const [selectedRows, setSelectedRows] = useState<Set<string | number>>(new Set())

    // Refs for scrolling to selected row
    const rowRefs = useRef<Map<string | number, HTMLTableRowElement | null>>(new Map())

    // Find the current trace from pageTraces (always gets latest data)
    const traceInFilteredList = selectedTraceId
        ? pageTraces.find(trace => trace.traceId === selectedTraceId) ?? null
        : null

    // If trace is not in filtered list but we have a selectedTraceId, fetch it by ID
    // This handles cases where the trace is outside the current time range
    const shouldFetchTrace = !!selectedTraceId && !traceInFilteredList
    const { data: fetchedTrace, isLoading: isLoadingTrace } = useQuery({
        queryKey: ['trace', selectedTraceId],
        queryFn: () => getTrace(selectedTraceId!),
        enabled: shouldFetchTrace,
    })

    // Tenant-defined custom columns. Rendered after the fixed columns; managed
    // via the Columns dialog. Each reads a value the backend resolved into
    // trace.customColumns keyed by the column key.
    const { data: customColumnDefs = EMPTY_CUSTOM_COLUMNS } = useQuery({
        queryKey: CUSTOM_COLUMNS_QUERY_KEY,
        queryFn: () => listCustomColumns(),
        staleTime: 60_000,
    })

    // Use trace from filtered list if available, otherwise use fetched trace
    const currentTrace = traceInFilteredList || fetchedTrace || null

    // Navigation helpers
    const currentIndex = selectedTraceId
        ? pageTraces.findIndex(trace => trace.traceId === selectedTraceId)
        : -1

    const canGoPrevious = currentIndex > 0
    const canGoNext = currentIndex >= 0 && currentIndex < pageTraces.length - 1

    const handlePrevious = () => {
        if (canGoPrevious) {
            navigate({
                search: (prev) => ({
                    ...prev,
                    trace: pageTraces[currentIndex - 1].traceId
                })
            })
        }
    }

    const handleNext = () => {
        if (canGoNext) {
            navigate({
                search: (prev) => ({
                    ...prev,
                    trace: pageTraces[currentIndex + 1].traceId
                })
            })
        }
    }

    const handleSheetClose = () => {
        navigate({
            search: (prev) => ({
                ...prev,
                trace: undefined,
                span: undefined,
            })
        })
    }

    const handleRowClick = (trace: Trace) => {
        navigate({
            search: (prev) => ({
                ...prev,
                trace: trace.traceId
            })
        })
    }

    const handleCopy = async (text: string) => {
        await copyToClipboard(text)
        toast.success(`Trace ID copied to clipboard`)
        setIsCopied(true)
        setTimeout(() => setIsCopied(false), 2000)
    }

    // Keyboard navigation
    useKeyboardKeys(
        ['ArrowUp', 'ArrowDown'],
        (key) => {
            if (key === 'ArrowUp') {
                handlePrevious()
            } else if (key === 'ArrowDown') {
                handleNext()
            }
        },
        {
            enabled: isExpanded,
            preventDefault: true
        }
    )

    // Scroll selected trace into view when it changes
    useEffect(() => {
        if (selectedTraceId && rowRefs.current.has(selectedTraceId)) {
            const rowElement = rowRefs.current.get(selectedTraceId)
            if (rowElement) {
                rowElement.scrollIntoView({
                    behavior: 'smooth',
                    block: 'nearest',
                })
            }
        }
    }, [selectedTraceId])

    const columns: ColumnConfig[] = [
        {
            id: 'status',
            header: '',
            width: 40,
            minWidth: 40,
            maxWidth: 40,
            render: (trace: Trace) => {
                // Determine error status based on root span status only
                // errorCount includes non-critical errors (like cache misses) which shouldn't mark the trace as failed
                const isError = trace.status?.toUpperCase() === 'ERROR'
                return (
                    <div className='flex items-center justify-center'>
                        <span
                            title={isError ? 'Error' : 'OK'}
                            className={cn(
                                'size-2 rounded-full ring-4',
                                isError
                                    ? 'bg-rose-400 ring-rose-500/15'
                                    : 'bg-emerald-400/80 ring-emerald-500/10',
                            )}
                        />
                    </div>
                )
            },
        },
        {
            id: 'time',
            header: 'Time',
            width: 150,
            minWidth: 120,
            render: (trace: Trace) => (
                <span className='text-[13px] text-white/70 tabular-nums'>
                    {formatRelativeTime(trace.startTime)}
                </span>
            ),
        },
        {
            id: 'trace_name',
            header: 'Trace Name',
            width: 190,
            minWidth: 120,
            render: (trace: Trace) => {
                const client = trace.customColumns?.[RESERVED_CLIENT_KEY]
                const name =
                    trace.customColumns?.[RESERVED_TRACE_NAME_KEY] || client
                if (!name) {
                    return <span className='text-white/30'>—</span>
                }
                return (
                    <span className='flex items-center gap-1.5 min-w-0'>
                        {client ? (
                            <ProviderDisplay
                                providerName={CLIENT_TO_PROVIDER[client] ?? client}
                                isActive={false}
                                useImage={true}
                                size='sm'
                            />
                        ) : (
                            <Iconify.Icon
                                icon='iconamoon:category-light'
                                className='size-4 text-white/40 shrink-0'
                            />
                        )}
                        <span className='text-sm text-white/80 truncate'>
                            {name}
                        </span>
                    </span>
                )
            },
        },
        {
            id: 'trace_id',
            header: 'Trace ID',
            width: 120,
            minWidth: 90,
            render: (trace: Trace) =>
                trace.traceId ? (
                    <span
                        className='font-mono text-xs text-white/50 truncate block cursor-pointer hover:text-white/80'
                        title={`${trace.traceId} (click to copy)`}
                        onClick={(e) => {
                            e.stopPropagation()
                            copyToClipboard(trace.traceId)
                            toast.success('Trace ID copied')
                        }}
                    >
                        {trace.traceId.slice(0, 12)}
                    </span>
                ) : (
                    <span className='text-xs text-white/30'>-</span>
                ),
        },
        {
            id: 'duration',
            header: 'Duration',
            width: 120,
            minWidth: 100,
            render: (trace: Trace) => {
                // Grade by magnitude so slow traces pop: <1s neutral, 1-5s amber,
                // >5s rose. Color is a signal, not decoration.
                const ms = safeBigIntToNumber(trace.totalDuration as any) / 1_000_000
                const tone =
                    ms >= 5000 ? 'text-rose-300' : ms >= 1000 ? 'text-amber-300' : 'text-white/80'
                return (
                    <span className={cn('font-mono text-sm tabular-nums', tone)}>
                        {formatDuration(trace.totalDuration)}
                    </span>
                )
            },
        },
        {
            id: 'provider',
            header: 'Provider',
            width: 140,
            minWidth: 120,
            render: (trace: Trace) => {
                // No explicit provider? Infer one from the model id so external
                // telemetry (e.g. Claude Code) still shows a real logo.
                const model = trace.servedModel || trace.llmModel || trace.requestedModel
                const provider = trace.provider || inferProviderFromModel(model)
                return (
                    <div className='inline-flex items-center gap-2'>
                        <div className='flex items-center justify-center size-7 shrink-0 rounded bg-brand-main-600 border border-brand-main-500'>
                            <ProviderDisplay
                                providerName={provider || 'N/A'}
                                isActive={false}
                                useImage={true}
                                size='sm'
                            />
                        </div>
                        <span className='text-xs text-white/90 font-medium'>
                            {provider ? capitalize(provider) : '—'}
                        </span>
                    </div>
                )
            },
        },
        {
            id: 'model',
            header: 'Model',
            width: 250,
            minWidth: 200,
            maxWidth: 350,
            render: (trace: Trace) => (
                <div className='flex items-center gap-2 py-1'>
                    <span className='break-words text-sm truncate'>
                        {trace.servedModel || trace.llmModel || trace.requestedModel || '—'}
                    </span>
                </div>
            ),
        },
        {
            id: 'type',
            header: 'Type',
            width: 170,
            minWidth: 110,
            render: (trace: Trace) => {
                const kinds = trace.traceKinds ?? []
                // Plain gateway calls (no agent/workflow/sandbox spans) fall back to
                // the chat/embeddings method, which is their effective type.
                if (kinds.length === 0) {
                    return (
                        <Badge
                            variant='outline'
                            className='text-xs py-0.5 bg-brand-main-700/40 border-brand-main-500 text-white/60'
                        >
                            {getMethod(trace)}
                        </Badge>
                    )
                }
                return (
                    <div className='flex items-center gap-1 flex-wrap'>
                        {kinds.map((k) => (
                            <Badge
                                key={k}
                                variant='outline'
                                className='text-xs py-0.5 bg-brand-main-700/50 border-brand-main-500 text-white/80 capitalize'
                            >
                                {k}
                            </Badge>
                        ))}
                    </div>
                )
            },
        },
        {
            id: 'user',
            header: 'User',
            width: 130,
            minWidth: 90,
            render: (trace: Trace) =>
                trace.userId ? (
                    <span className='flex items-center gap-1 text-xs text-white/70 truncate'>
                        <User className='w-3 h-3 text-white/40 shrink-0' />
                        <span className='truncate'>{trace.userId}</span>
                    </span>
                ) : (
                    <span className='text-xs text-white/30'>-</span>
                ),
        },
        {
            id: 'session',
            header: 'Session',
            width: 130,
            minWidth: 90,
            render: (trace: Trace) =>
                trace.sessionId ? (
                    <span className='flex items-center gap-1 text-xs text-white/70 font-mono truncate'>
                        <Hash className='w-3 h-3 text-white/40 shrink-0' />
                        <span className='truncate'>{trace.sessionId}</span>
                    </span>
                ) : (
                    <span className='text-xs text-white/30'>-</span>
                ),
        },
        {
            id: 'thread',
            header: 'Thread',
            width: 130,
            minWidth: 90,
            render: (trace: Trace) =>
                trace.threadId ? (
                    <span className='flex items-center gap-1 text-xs text-white/70 font-mono truncate'>
                        <GitBranch className='w-3 h-3 text-white/40 shrink-0' />
                        <span className='truncate'>{trace.threadId}</span>
                    </span>
                ) : (
                    <span className='text-xs text-white/30'>-</span>
                ),
        },
        {
            id: 'input',
            header: 'Input',
            width: 300,
            maxWidth: 400,
            minWidth: 200,
            resizable: true,
            render: (trace: Trace) => {
                const preview = getInputPreview(trace.traceInput)
                return (
                    <span className='text-xs text-white/70 truncate block'>{preview}</span>
                )
            },
        },
        {
            id: 'output',
            header: 'Output',
            width: 300,
            maxWidth: 400,
            minWidth: 200,
            resizable: true,
            render: (trace: Trace) => {
                const preview = getOutputPreview(trace.traceOutput)
                return (
                    <span className='text-xs text-white/70 truncate block'>{preview}</span>
                )
            },
        },
        {
            id: 'cost',
            header: 'Cost',
            width: 110,
            minWidth: 90,
            render: (trace: Trace) => (
                <span className='font-mono text-xs text-white/90'>
                    {formatCost(trace.totalCost)}
                </span>
            ),
        },
        {
            id: 'tokens',
            header: 'Tokens',
            width: 120,
            minWidth: 90,
            render: (trace: Trace) => {
                const total = trace.tokenBreakdown?.totalTokens
                const formatted = formatTokensCompact(total)
                if (formatted === '-') return <span className='text-xs text-white/40'>-</span>
                return (
                    <span className='font-mono text-xs text-white/90 flex items-center gap-1'>
                        <Zap className='w-3 h-3 text-white/40' />
                        {formatted}
                    </span>
                )
            },
        },
        {
            id: 'input_tokens',
            header: 'In Tokens',
            width: 100,
            minWidth: 80,
            render: (trace: Trace) => {
                const v = trace.tokenBreakdown?.inputTokens
                if (!v || Number(v) <= 0) return <span className='text-xs text-white/30'>-</span>
                return (
                    <span className='font-mono text-xs text-white/90'>
                        {formatTokensCompact(v)}
                    </span>
                )
            },
        },
        {
            id: 'output_tokens',
            header: 'Out Tokens',
            width: 100,
            minWidth: 80,
            render: (trace: Trace) => {
                const v = trace.tokenBreakdown?.outputTokens
                if (!v || Number(v) <= 0) return <span className='text-xs text-white/30'>-</span>
                return (
                    <span className='font-mono text-xs text-white/90'>
                        {formatTokensCompact(v)}
                    </span>
                )
            },
        },
        {
            id: 'cached',
            header: 'Cached',
            width: 100,
            minWidth: 70,
            render: (trace: Trace) => {
                const cached = trace.tokenBreakdown?.promptDetails?.cachedTokens
                if (!cached || Number(cached) <= 0) {
                    return <span className='text-xs text-white/30'>-</span>
                }
                return (
                    <span className='font-mono text-xs text-white/70 flex items-center gap-1'>
                        <Database className='w-3 h-3 text-white/40' />
                        {formatTokensCompact(cached)}
                    </span>
                )
            },
        },
        {
            id: 'reasoning',
            header: 'Reasoning',
            width: 100,
            minWidth: 80,
            render: (trace: Trace) => {
                const reasoning = trace.tokenBreakdown?.completionDetails?.reasoningTokens
                if (!reasoning || Number(reasoning) <= 0) {
                    return <span className='text-xs text-white/30'>-</span>
                }
                return (
                    <span className='font-mono text-xs text-white/70 flex items-center gap-1'>
                        <Brain className='w-3 h-3 text-white/40' />
                        {formatTokensCompact(reasoning)}
                    </span>
                )
            },
        },
        {
            id: 'errors',
            header: 'Errors',
            width: 80,
            minWidth: 60,
            render: (trace: Trace) => {
                const n = trace.errorCount || 0
                if (n <= 0) return <span className='text-xs text-white/30'>-</span>
                return (
                    <Badge
                        variant='outline'
                        className='text-xs py-0.5 bg-rose-500/10 text-rose-400 border-rose-500/30'
                    >
                        {n}
                    </Badge>
                )
            },
        },
        {
            id: 'metadata',
            header: 'Metadata',
            width: 110,
            minWidth: 80,
            render: (trace: Trace) => {
                const count = trace.metadata ? Object.keys(trace.metadata).length : 0
                if (count === 0) return <span className='text-xs text-white/30'>-</span>
                return (
                    <Badge
                        variant='outline'
                        className='text-xs py-0.5 bg-brand-main-700/50 border-brand-main-500 text-white/70'
                    >
                        {count} {count === 1 ? 'key' : 'keys'}
                    </Badge>
                )
            },
        },
        {
            id: 'spans',
            header: 'Spans',
            width: 80,
            minWidth: 60,
            render: (trace: Trace) => (
                <span className='font-mono text-xs text-white/70 flex items-center gap-1'>
                    <Layers className='w-3 h-3 text-white/40' />
                    {trace.spanCount || '-'}
                </span>
            ),
        },
    ]

    // Append the tenant's custom columns after the fixed set.
    for (const def of customColumnDefs) {
        columns.push({
            id: `custom:${def.key}`,
            header: def.label || def.key,
            width: 130,
            minWidth: 90,
            render: (trace: Trace) => (
                <span className='text-xs text-white/80 truncate block'>
                    {formatCustomColumnValue(trace.customColumns?.[def.key], def.valueType)}
                </span>
            ),
        })
    }

    return (
        <div className='flex-1 min-h-0 flex flex-col overflow-auto scrollbar-macos'>
            <ResponsiveTable
                columns={columns}
                data={pageTraces}
                isLoading={isLoading}
                onRowClick={handleRowClick}
                enableSelection
                selectedRows={selectedRows}
                onSelectionChange={setSelectedRows}
                rowKey={(trace) => trace.traceId}
                rowClassName={(trace) => cn(
                    'transition-colors',
                    trace.traceId === selectedTraceId
                        ? 'bg-brand-secondary-500/20'
                        : 'hover:bg-brand-main-700/30',
                )}
                rowRefs={rowRefs}
                minTableWidth='1800px'
                enableVirtualization={true}
                estimatedRowHeight={41}
                emptyMessage={
                    <div className='flex text-sm items-center justify-center'>
                        {/* State 1: Error State */}
                        {error ? (
                            <div className='flex flex-col items-center justify-center space-y-3 text-center px-4'>
                                <AlertCircle className='size-12 text-rose-400' />
                                <div className='space-y-1'>
                                    <div className='text-white/90 font-semibold'>Error Loading Traces</div>
                                    <div className='text-white/50 text-xs max-w-md'>
                                        {error.message || 'An unexpected error occurred while loading traces.'}
                                    </div>
                                </div>
                            </div>
                        ) : /* State 2: Empty/Onboarding State - First time user, no data yet */
                            hasInstanceData === false && pageTraces.length === 0 && !isLoading ? (
                                <div className='flex flex-col items-center justify-center'>
                                    <div className='relative mb-6'>
                                        <div className='absolute inset-0 bg-brand-secondary-500/20 rounded-full blur-xl' />
                                        <div className='relative rounded-xl border border-brand-main-600 bg-brand-main-800/80 p-4'>
                                            <Iconify.Icon icon='lucide:list-tree' className='size-8 text-brand-secondary-400' />
                                        </div>
                                    </div>
                                    <h3 className='text-base font-medium text-white mb-2'>Welcome to Everstack Traces</h3>
                                    <p className='text-sm text-white/50 max-w-sm text-center leading-relaxed mb-4'>
                                        Start sending requests through your gateway to see traces appear here in real-time.
                                    </p>
                                    <div className='p-3 bg-brand-main-900/50 rounded-lg border border-brand-main-600/30 max-w-lg'>
                                        <div className='text-white/70 text-xs text-left space-y-2'>
                                            <div className='font-semibold text-white/90'>Getting Started:</div>
                                            <ol className='list-decimal list-inside space-y-1 text-white/60'>
                                                <li>Configure your API key in the gateway settings</li>
                                                <li>Send your first request through the gateway</li>
                                                <li>Watch your traces appear here automatically</li>
                                            </ol>
                                        </div>
                                    </div>
                                </div>
                            ) : /* State 3: Listening State - Waiting for traces */
                                pageTraces.length === 0 ? (
                                    isLiveMode ? (
                                        <div className='flex items-center justify-center space-x-2'>
                                            <Loader2 className='size-4 animate-spin text-brand-main-100' />
                                            <span className='text-brand-main-100 font-normal'>Listening for traces...</span>
                                        </div>
                                    ) : isLoading ? (
                                        <div className='flex items-center justify-center space-x-2'>
                                            <Loader2 className='size-4 animate-spin text-brand-main-100' />
                                            <span className='text-brand-main-100 font-normal'>Loading traces...</span>
                                        </div>
                                    ) : (
                                        <div className='flex flex-col items-center justify-center space-y-3 text-center px-4'>
                                            <Iconify.Icon icon="tabler:search-off" className='size-10 text-white/30' />
                                            <div className='space-y-1'>
                                                <div className='text-white/90 font-semibold'>No traces found</div>
                                                <div className='text-white/50 text-xs max-w-md'>
                                                    No traces found for the selected time range. Try adjusting your filters or time range.
                                                </div>
                                            </div>
                                        </div>
                                    )
                                ) : null}
                    </div>
                }
                renderRow={(trace, columns) =>
                    columns.map((column, colIdx) => (
                        <div
                            key={colIdx}
                            className={`px-4 py-1 flex items-center text-white/90 min-w-0 ${column.className || ''}`}
                        >
                            {column.render ? column.render(trace) : null}
                        </div>
                    ))
                }
                onScrollNearEnd={fetchNextPage}
                isLoadingMore={isFetchingMore}
            />
            <Sheet open={isExpanded} onOpenChange={handleSheetClose}>
                <SheetContent side='right' className='min-w-2/3 overflow-y-auto scrollbar-macos'>
                    <TooltipProvider>
                        <SheetHeader className='w-full max-h-[39px]'>
                            <div className='flex items-center justify-between w-full'>
                                <SheetTitle className='flex items-center mr-2'>
                                    <div className='flex items-center gap-2 mr-2'>
                                        <NavigationButtons
                                            canGoPrevious={canGoPrevious}
                                            canGoNext={canGoNext}
                                            onPrevious={handlePrevious}
                                            onNext={handleNext}
                                            previousLabel='Previous Trace'
                                            nextLabel='Next Trace'
                                            iconClassName='size-3'
                                        />
                                    </div>
                                    {selectedTraceId && (
                                        <div className='flex items-center justify-start gap-2 py-2 text-white font-semibold'>
                                            <Tooltip content={
                                                <div className='flex items-center gap-2 px-2 py-1'>
                                                    <span className='text-white/90 text-xs'>Copy Trace ID</span>
                                                </div>
                                            }>
                                                <Badge variant='secondary' className='text-xs rounded-sm py-1.5' onClick={() => handleCopy(selectedTraceId)}>
                                                    <span className='text-white/90 text-xs'>{selectedTraceId}</span>
                                                </Badge>
                                                {/* copy trace id and show check icon if copied */}
                                            </Tooltip>
                                            {isCopied && (
                                                <div>
                                                    <Check className='size-3 text-green-500' />
                                                </div>
                                            )}
                                            <Link
                                                to="/observability/traces/compare"
                                                search={{ a: selectedTraceId }}
                                                className="inline-flex items-center gap-1 text-[11px] font-normal text-white/50 hover:text-brand-secondary-300 border border-brand-main-500 rounded px-2 py-0.5 transition-colors"
                                                title="Compare this trace with another"
                                            >
                                                <GitCompare className="h-3 w-3" />
                                                Compare
                                            </Link>
                                        </div>
                                    )}
                                </SheetTitle>
                            </div>
                        </SheetHeader>
                        {isLoadingTrace && shouldFetchTrace ? (
                            <div className="flex items-center justify-center h-64">
                                <div className="flex flex-col items-center gap-2">
                                    <Loader2 className="w-6 h-6 animate-spin text-white/70" />
                                    <span className="text-white/70 text-sm">Loading trace...</span>
                                </div>
                            </div>
                        ) : currentTrace ? (
                            <TraceSheet
                                trace={currentTrace}
                                traces={pageTraces}
                            />
                        ) : selectedTraceId ? (
                            <div className="flex items-center justify-center h-64">
                                <div className="flex flex-col items-center gap-2 text-center px-4">
                                    <Iconify.Icon icon="tabler:alert-circle" className="size-12 text-white/30" />
                                    <div className="text-white/90 font-semibold">Trace not found</div>
                                    <div className="text-white/50 text-xs">
                                        Trace ID: <span className="font-mono">{selectedTraceId}</span>
                                    </div>
                                </div>
                            </div>
                        ) : null}
                    </TooltipProvider>
                </SheetContent>
            </Sheet>
        </div>
    )
}
