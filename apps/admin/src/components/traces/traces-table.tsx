import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { Copy, Iconify, Loader2, ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'
import dayjs from 'dayjs'
import relativeTime from 'dayjs/plugin/relativeTime'
import { useState, useRef, useEffect } from 'react'
import { ChevronDown, ChevronUp, Check } from 'lucide-react'
import { Route } from '@/routes/observability/traces'
import { useKeyboardKeys } from '@/hooks/use-keyboard-key'
import { TraceSheet } from './trace-sheet'

dayjs.extend(relativeTime)

const { Sheet, SheetHeader, SheetContent, SheetTitle, TableCell, Badge, Button, Tooltip, TooltipProvider } = ui

// Format timestamp to relative time
function formatTimestamp(timestamp: any): string {
    if (!timestamp) return 'N/A'
    const date = timestamp.toDate ? timestamp.toDate() : new Date(timestamp)
    return dayjs(date).fromNow()
}

// Format milliseconds or nanoseconds to human-readable
function formatDuration(duration: number | bigint): string {
    const num = typeof duration === 'bigint' ? Number(duration) : duration
    // Duration is in nanoseconds from OTEL
    const ms = num / 1_000_000
    if (ms < 1000) return `${ms.toFixed(0)}ms`
    return `${(ms / 1000).toFixed(2)}s`
}

// Truncate trace ID for display
function truncateTraceId(traceId: string): string {
    if (!traceId) return 'N/A'
    return `${traceId.substring(0, 8)}...${traceId.substring(traceId.length - 8)}`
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

// Extract first choice from output JSON
function getOutputPreview(traceOutput: string): string {
    if (!traceOutput) return 'N/A'
    try {
        const choices = JSON.parse(traceOutput)
        if (Array.isArray(choices) && choices.length > 0) {
            const firstChoice = choices[0]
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

    selectedTraceId: selectedTraceIdProp
}: {
    pageTraces: Trace[],
    isLoading?: boolean,
    isLiveMode?: boolean,
    selectedTraceId?: string
}) => {
    const navigate = Route.useNavigate()
    const selectedTraceId = selectedTraceIdProp || null
    const isExpanded = !!selectedTraceId
    const [isCopied, setIsCopied] = useState(false)

    // Selection state for checkboxes
    const [selectedRows, setSelectedRows] = useState<Set<string | number>>(new Set())

    // Log selection changes (optional - for debugging)
    useEffect(() => {
        if (selectedRows.size > 0) {
            console.log('Selected traces:', Array.from(selectedRows))
        }
    }, [selectedRows])

    // Refs for scrolling to selected row
    const rowRefs = useRef<Map<string | number, HTMLTableRowElement | null>>(new Map())

    // Find the current trace from pageTraces (always gets latest data)
    const currentTrace = selectedTraceId
        ? pageTraces.find(trace => trace.traceId === selectedTraceId) ?? null
        : null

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
                trace: undefined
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
            id: 'time',
            header: 'Time',
            width: 'minmax(120px, 0.8fr)',
            render: (trace: Trace) => (
                <span className='text-sm text-white/70'>
                    {formatTimestamp(trace.startTime)}
                </span>
            ),
        },
        {
            id: 'traceId',
            header: 'Trace ID',
            width: 'minmax(180px, 1fr)',
            render: (trace: Trace) => (
                <div className='flex items-center gap-2'>
                    <span className='font-mono text-xs text-white/90'>{truncateTraceId(trace.traceId)}</span>
                    <button
                        onClick={(e) => {
                            e.stopPropagation()
                            handleCopy(trace.traceId)
                        }}
                        className='opacity-0 group-hover:opacity-100 transition-opacity'
                    >
                        <Copy className='size-3 text-white/70 hover:text-white' />
                    </button>
                </div>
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
            width: 'minmax(150px, 1fr)',
            render: (trace: Trace) => (
                <div className='flex items-center gap-2'>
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
        {
            id: 'status',
            header: 'Status',
            width: 'minmax(80px, 0.5fr)',
            render: (trace: Trace) => (
                <Badge
                    variant={trace.status === 'success' ? 'success' : 'error'}
                    className='text-xs'
                >
                    {trace.status.toUpperCase()}
                </Badge>
            ),
        },
    ]

    return (
        <>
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
                emptyMessage={
                    <div className='flex text-sm items-center justify-center h-full'>
                        {pageTraces.length === 0 ? (
                            <div className='flex items-center justify-center h-full space-x-2'>
                                <Loader2 className='w-4 h-4 animate-spin text-white/70' />
                                <span className='text-white/70'>Waiting for traces...</span>
                            </div>
                        ) : (
                            <div className='flex items-center justify-center h-full space-x-2'>
                                <span className='text-white/70'>No traces found.</span>
                            </div>
                        )}
                    </div>
                }
                // loadingState={
                //     <div className='w-full flex-1 flex items-start justify-start space-x-2'>
                //         <Loader2 className='w-4 h-4 animate-spin text-white/70' />
                //         <span className='text-white/70'>Loading...</span>
                //     </div>
                // }
                minTableWidth='1400px'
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
            />
            <Sheet open={isExpanded} onOpenChange={handleSheetClose}>
                <SheetContent side='right' className='min-w-2/3 overflow-y-auto scrollbar-macos'>
                    <SheetHeader className='w-full min-h-12'>
                        <div className='flex items-center justify-between w-full'>
                            <SheetTitle>
                                {currentTrace && (
                                    <>
                                        <div className='flex items-center justify-start gap-2 py-2.5 text-white font-semibold'>
                                            <div className='flex items-center border border-white/10 rounded-sm px-2 py-0.5 gap-2'>
                                                <Iconify.Icon icon="tabler:graph" className='size-4 text-white/90' />
                                                <span className='text-white/90 text-sm'>Trace</span>
                                            </div>
                                            {currentTrace && (
                                                <div className='text-white/90 font-mono text-xs'>
                                                    {currentTrace.traceId}
                                                </div>
                                            )}
                                            {/* copy trace id and show check icon if copied */}
                                            <div>
                                                {isCopied ? (
                                                    <Check className='size-3 text-green-500' />
                                                ) : (
                                                    <Copy
                                                        className='size-3 text-white/90 cursor-pointer'
                                                        onClick={() => handleCopy(currentTrace?.traceId || '')}
                                                    />
                                                )}
                                            </div>
                                        </div>
                                    </>
                                )}
                            </SheetTitle>
                            <div className='flex items-center gap-2 mr-2'>
                                <TooltipProvider>
                                    <Tooltip content={
                                        <div className='flex items-center gap-2 px-2 py-1'>
                                            <span className='text-white/90 text-xs'>Previous trace</span>
                                            <kbd className='px-1.5 py-0.5 text-xs font-semibold bg-white/10 border border-white/20 rounded'>↑</kbd>
                                        </div>
                                    }>
                                        <Button
                                            variant='secondary'
                                            size='sm'
                                            disabled={!canGoPrevious}
                                            onClick={handlePrevious}
                                            tabIndex={-1}
                                        >
                                            <ChevronUp className='size-4' />
                                        </Button>
                                    </Tooltip>
                                </TooltipProvider>
                                <TooltipProvider>
                                    <Tooltip content={
                                        <div className='flex items-center gap-2 px-2 py-1'>
                                            <span className='text-white/90 text-xs'>Next trace</span>
                                            <kbd className='px-1.5 py-0.5 text-xs font-semibold bg-white/10 border border-white/20 rounded'>↓</kbd>
                                        </div>
                                    }>
                                        <Button
                                            variant='secondary'
                                            size='sm'
                                            disabled={!canGoNext}
                                            onClick={handleNext}
                                            tabIndex={-1}
                                        >
                                            <ChevronDown className='size-4' />
                                        </Button>
                                    </Tooltip>
                                </TooltipProvider>
                            </div>
                        </div>
                    </SheetHeader>
                    {currentTrace && (
                        <TraceSheet
                            trace={currentTrace}
                            traces={pageTraces}
                        />
                    )}
                </SheetContent>
            </Sheet>
        </>
    )
}

