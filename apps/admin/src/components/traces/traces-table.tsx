import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { Iconify, Loader2, ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'
import { formatRelativeTime } from '@everstack/utils/functions/datetime'
import { useState, useRef, useEffect } from 'react'
import { Check, AlertCircle, CheckCircle2 } from 'lucide-react'
import { Route } from '@/routes/observability/traces'
import { NavigationButtons } from '../common/navigation-buttons'
import { useKeyboardKeys } from '@/hooks/use-keyboard-key'
import { TraceSheet } from './trace-sheet'
import { useQuery } from '@tanstack/react-query'
import { getTrace } from '@/server/traces'

const { Sheet, SheetHeader, SheetContent, SheetTitle, Badge, Tooltip, TooltipProvider } = ui

// Format milliseconds or nanoseconds to human-readable
function formatDuration(duration: number | bigint): string {
    const num = typeof duration === 'bigint' ? Number(duration) : duration
    // Duration is in nanoseconds from OTEL
    const ms = num / 1_000_000
    if (ms < 1000) return `${ms.toFixed(0)}ms`
    return `${(ms / 1000).toFixed(2)}s`
}

// Truncate text for preview
function truncateText(text: string, maxLength: number = 50): string {
    if (!text) return 'N/A'
    if (text.length <= maxLength) return text
    return `${text.substring(0, maxLength)}...`
}

// Extract first message from input JSON
function getInputPreview(traceInput: string): string {
    if (!traceInput) return 'N/A'
    try {
        const messages = JSON.parse(traceInput)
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

            return truncateText(String(content), 60)
        }
        return truncateText(traceInput, 60)
    } catch {
        return truncateText(traceInput, 60)
    }
}

// Extract first choice from output JSON (handles both chat and embedding outputs)
function getOutputPreview(traceOutput: string, isEmbedding: boolean = false): string {
    if (!traceOutput) return 'N/A'
    
    // If this is a pre-formatted embedding summary string, display it directly
    if (isEmbedding || traceOutput.includes('dim') || traceOutput.includes('Embedding')) {
        // Check if it's already a formatted string like "[1536 dim, ‖v‖=1.00, hash:abc123]"
        if (traceOutput.startsWith('[') && traceOutput.includes('dim')) {
            return truncateText(traceOutput, 60)
        }
    }
    
    try {
        const parsed = JSON.parse(traceOutput)
        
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

            return truncateText(String(content), 60)
        }
        return truncateText(traceOutput, 60)
    } catch {
        return truncateText(traceOutput, 60)
    }
}

// Format cost
function formatCost(cost: number): string {
    if (!cost || cost === 0) return '-'
    if (cost < 0.0001) return '<$0.0001'
    return `$${cost.toFixed(4)}`
}

export const TracesTable = ({
    pageTraces,
    isLoading,
    selectedTraceId: selectedTraceIdProp,
    hasInstanceData,
    isLiveMode,
    fetchNextPage,
    isFetchingMore,
}: {
    pageTraces: Trace[],
    isLoading?: boolean,
    isLiveMode?: boolean,
    selectedTraceId?: string,
    hasInstanceData?: boolean,
    fetchNextPage?: () => void,
    hasMore?: boolean,
    isFetchingMore?: boolean,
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
            width: '20px',
            render: (trace: Trace) => {
                // Determine error status based on root span status only
                // errorCount includes non-critical errors (like cache misses) which shouldn't mark the trace as failed
                const isError = trace.status?.toUpperCase() === 'ERROR'
                return (
                    <div className='flex items-center justify-center'>
                        {isError ? (
                            <AlertCircle className='w-4 h-4 text-rose-400' />
                        ) : (
                            <CheckCircle2 className='w-4 h-4 text-emerald-400/50' />
                        )}
                    </div>
                )
            },
        },
        {
            id: 'time',
            header: 'Time',
            width: 'minmax(120px, 0.8fr)',
            render: (trace: Trace) => (
                <span className='text-sm text-white/70'>
                    {formatRelativeTime(trace.startTime)}
                </span>
            ),
        },
        {
            id: 'duration',
            header: 'Duration',
            width: 'minmax(100px, 0.6fr)',
            render: (trace: Trace) => (
                <span className='font-mono text-sm'>{formatDuration(trace.totalDuration)}</span>
            ),
        },
        {
            id: 'spans',
            header: 'Spans',
            width: 'minmax(80px, 0.5fr)',
            render: (trace: Trace) => (
                <span className='font-mono text-sm'>{trace.spanCount}</span>
            ),
        },
        {
            id: 'model',
            header: 'Model',
            width: 'minmax(300px, 1fr)',
            render: (trace: Trace) => (
                <div className='flex items-center gap-2 py-1'>
                    <span className='break-words text-sm'>
                        {trace.servedModel || trace.llmModel || trace.requestedModel || 'N/A'}
                    </span>
                </div>
            ),
        },
        {
            id: 'input',
            header: 'Input',
            width: 'minmax(200px, 1.5fr)',
            render: (trace: Trace) => (
                <span className='text-xs text-white/70 truncate'>
                    {getInputPreview(trace.traceInput)}
                </span>
            ),
        },
        {
            id: 'output',
            header: 'Output',
            width: 'minmax(200px, 1.5fr)',
            render: (trace: Trace) => (
                <span className='text-xs text-white/70 truncate'>
                    {getOutputPreview(trace.traceOutput)}
                </span>
            ),
        },
        {
            id: 'cost',
            header: 'Cost',
            width: 'minmax(80px, 0.5fr)',
            render: (trace: Trace) => (
                <span className='font-mono text-xs text-white/90'>
                    {formatCost(trace.totalCost)}
                </span>
            ),
        },
        {
            id: 'userId',
            header: 'User ID',
            width: 'minmax(120px, 0.8fr)',
            render: (trace: Trace) => (
                <span className='font-mono text-xs text-white/70 truncate'>
                    {trace.userId || '-'}
                </span>
            ),
        },
    ]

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
                rowClassName={(trace) => trace.traceId === selectedTraceId ? 'bg-brand-secondary-500/20' : ''}
                rowRefs={rowRefs}
                minTableWidth='1400px'
                emptyMessageClassName='bg-brand-secondary-600/10 h-full flex items-start justify-start'
                enableVirtualization={true}
                estimatedRowHeight={41}
                emptyMessage={
                    <div className='w-full h-full flex items-start justify-start'>
                        <div className='flex text-sm items-center justify-center'>
                            {hasInstanceData === false && pageTraces.length === 0 && !isLoading ? (
                                <div className='flex flex-col items-center justify-center space-y-3 text-center px-4'>
                                    <Iconify.Icon icon="tabler:database-off" className='size-12 text-white/30' />
                                    <div className='space-y-1'>
                                        <div className='text-white/90 font-semibold'>Welcome to Everstack Traces</div>
                                        <div className='text-white/50 text-xs max-w-md'>
                                            Start sending requests through your gateway to see traces appear here in real-time.
                                        </div>
                                    </div>
                                </div>
                            ) : pageTraces.length === 0 ? (
                                isLiveMode ? (
                                    <div className='flex items-center justify-center space-x-2'>
                                        <Loader2 className='w-4 h-4 animate-spin text-white/70' />
                                        <span className='text-white/70'>Listening for traces...</span>
                                    </div>
                                ) : (
                                    isLoading ? (
                                        <div className='flex items-center justify-center space-x-2'>
                                            <Loader2 className='w-4 h-4 animate-spin text-white/70' />
                                            <span className='text-white/70'>Loading traces...</span>
                                        </div>
                                    ) : (
                                        <div className='flex items-center justify-center space-x-2'>
                                            <span className='text-white/70'>No traces found for this time range.</span>
                                        </div>
                                    )
                                )
                            ) : null}
                        </div>
                    </div>
                }
                renderRow={(trace, columns) => (
                    <>
                        {columns.map((column, colIdx) => (
                            <div
                                key={colIdx}
                                className={`px-4 py-1 flex items-center text-white/90 min-w-0 ${column.className || ''}`}
                            >
                                {column.render ? column.render(trace) : null}
                            </div>
                        ))}
                    </>
                )}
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

