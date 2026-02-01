import { ChatType, getChatTypeLabel } from '@/lib/chat-type'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { type RequestLog, type FunctionExecution } from '@everstack/proto/everstack/logs/v1/logs_pb'
import { Iconify, Loader2, ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'
import { formatRelativeTime } from '@everstack/utils/functions/datetime'
import dayjs from 'dayjs'
import { useState, useRef, useEffect } from 'react'
import { ProviderDisplay } from '../providers/provider-icon'
import { cn } from '@everstack/utils/functions/cn'
import { capitalize } from '@everstack/utils/functions/capitalize'
import { Check } from 'lucide-react'
import { NavigationButtons } from '../common/navigation-buttons'
import { Route } from '@/routes/observability/logs'
import { useKeyboardKeys } from '@/hooks/use-keyboard-key'
import { useNavigate } from '@tanstack/react-router'
import { ExternalLink } from 'lucide-react'
import { safeBigIntToNumber } from '@/utils/trace-formatters'

const { Sheet, SheetHeader, SheetBody, SheetContent, SheetTitle, Badge, Button, Tooltip, TooltipProvider, Collapsible, CollapsibleTrigger, CollapsibleContent } = ui

// Format milliseconds to human-readable
function formatLatency(ms: number | bigint): string {
    const num = typeof ms === 'bigint' ? safeBigIntToNumber(ms) : ms
    if (num < 1000) return `${num}ms`
    return `${(num / 1000).toFixed(2)}s`
}

// Format tokens with comma separators
function formatTokens(tokens: number | bigint): string {
    const num = typeof tokens === 'bigint' ? safeBigIntToNumber(tokens) : tokens
    return num.toLocaleString()
}

// Format cost in USD
function formatCost(cost: number): string {
    return `$${cost.toFixed(4)}`
}

export const LogsTable = ({
    pageLogs,
    isLoading,
    selectedLogId: selectedLogIdProp,
    hasInstanceData,
    isLiveMode,
    fetchNextPage,
    isFetchingMore,
}: {
    pageLogs: RequestLog[],
    isLoading?: boolean,
    isLiveMode?: boolean,
    selectedLogId?: string,
    hasInstanceData?: boolean,
    fetchNextPage?: () => void,
    hasMore?: boolean,
    isFetchingMore?: boolean,
}) => {
    const navigate = Route.useNavigate()
    const navigateToTraces = useNavigate()
    const selectedLogId = selectedLogIdProp || null
    const isExpanded = !!selectedLogId
    const [isCopied, setIsCopied] = useState(false)

    // Refs for scrolling to selected row
    const rowRefs = useRef<Map<string | number, HTMLTableRowElement | null>>(new Map())

    // Find the current log from pageLogs (always gets latest data)
    const currentLog = selectedLogId
        ? pageLogs.find(log => log.correlationId === selectedLogId) ?? null
        : null


    // Navigation helpers
    const currentIndex = selectedLogId
        ? pageLogs.findIndex(log => log.correlationId === selectedLogId)
        : -1

    const canGoPrevious = currentIndex > 0
    const canGoNext = currentIndex >= 0 && currentIndex < pageLogs.length - 1

    const handlePrevious = () => {
        if (canGoPrevious) {
            navigate({
                search: (prev) => ({
                    ...prev,
                    log: pageLogs[currentIndex - 1].correlationId
                })
            })
        }
    }

    const handleNext = () => {
        if (canGoNext) {
            navigate({
                search: (prev) => ({
                    ...prev,
                    log: pageLogs[currentIndex + 1].correlationId
                })
            })
        }
    }

    const handleSheetClose = () => {
        navigate({
            search: (prev) => ({
                ...prev,
                log: undefined
            })
        })
    }

    const handleRowClick = (log: RequestLog) => {
        navigate({
            search: (prev) => ({
                ...prev,
                log: log.correlationId
            })
        })
    }

    const handleCopy = async (text: string) => {
        await copyToClipboard(text)
        toast.success(`Log ID copied to clipboard`)
        setIsCopied(true)
        setTimeout(() => setIsCopied(false), 2000)
    }

    const handleViewTrace = () => {
        if (currentLog?.correlationId) {
            // Calculate a custom time range based on the log's timestamp
            // This ensures the trace is within the queried range
            const logStart = currentLog.firstTimestamp
                ? new Date(currentLog.firstTimestamp)
                : currentLog.timestamp
                    ? new Date((typeof currentLog.timestamp.seconds === 'bigint' ? safeBigIntToNumber(currentLog.timestamp.seconds) : Number(currentLog.timestamp.seconds)) * 1000)
                    : new Date()

            const logEnd = currentLog.timestamp
                ? new Date((typeof currentLog.timestamp.seconds === 'bigint' ? safeBigIntToNumber(currentLog.timestamp.seconds) : Number(currentLog.timestamp.seconds)) * 1000)
                : new Date()

            // Add 5 minute buffer on each side to ensure trace is captured
            const bufferMs = 5 * 60 * 1000
            const from = new Date(logStart.getTime() - bufferMs).toISOString()
            const to = new Date(logEnd.getTime() + bufferMs).toISOString()

            navigateToTraces({
                to: '/observability/traces',
                search: {
                    live: 'false',        // Pause live mode for historical data
                    range: 'custom',       // Use custom range
                    from,                  // Start of time window
                    to,                    // End of time window
                    correlationId: currentLog.correlationId
                }
            })
        }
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

    // Scroll selected log into view when it changes
    useEffect(() => {
        if (selectedLogId && rowRefs.current.has(selectedLogId)) {
            const rowElement = rowRefs.current.get(selectedLogId)
            if (rowElement) {
                rowElement.scrollIntoView({
                    behavior: 'smooth',
                    block: 'nearest',
                })
            }
        }
    }, [selectedLogId])

    const columns: ColumnConfig[] = [
        {
            id: 'time',
            header: 'Time',
            width: 150,
            minWidth: 120,
            render: (log: RequestLog) => (
                <span className='text-sm text-white/70'>
                    {formatRelativeTime(log.timestamp)}
                </span>
            ),
        },
        {
            id: 'provider',
            header: 'Provider',
            width: 140,
            minWidth: 120,
            render: (log: RequestLog) => (
                <div className='inline-flex items-center gap-2 bg-brand-main-800/50 border border-brand-main-600/30 rounded-md px-2.5 py-1 w-fit'>
                    <ProviderDisplay
                        providerName={log.provider || 'N/A'}
                        isActive={false}
                        useImage={true}
                    />
                    <span className='text-xs text-white/90 font-medium'>
                        {capitalize(log.provider || 'N/A')}
                    </span>
                </div>
            ),
        },
        {
            id: 'model',
            header: 'Model',
            width: 250,
            minWidth: 180,
            maxWidth: 350,
            render: (log: RequestLog) => (
                <div className='flex items-center gap-2 max-w-full overflow-hidden'>
                    <span className='break-words text-sm truncate'>{log.servedModel || log.model || 'N/A'}</span>
                    {log.fallbackOccurred && (
                        <Badge variant='warning' className='text-[10px] px-1.5 py-0 flex-shrink-0'>
                            FALLBACK
                        </Badge>
                    )}
                </div>
            ),
        },
        {
            id: 'latency',
            header: 'Latency',
            width: 110,
            minWidth: 90,
            render: (log: RequestLog) => (
                <span className='font-mono text-sm'>{formatLatency(log.latencyMs)}</span>
            ),
        },
        {
            id: 'tokens',
            header: 'Tokens',
            width: 110,
            minWidth: 90,
            render: (log: RequestLog) => (
                <span className='font-mono text-sm'>
                    {log.totalTokens > 0 ? formatTokens(log.totalTokens) : '-'}
                </span>
            ),
        },
        {
            id: 'cost',
            header: 'Cost',
            width: 110,
            minWidth: 90,
            render: (log: RequestLog) => (
                <span className='font-mono text-sm'>
                    {log.cost > 0 ? formatCost(log.cost) : '-'}
                </span>
            ),
        },
        {
            id: 'status',
            header: 'Status',
            width: 110,
            minWidth: 90,
            render: (log: RequestLog) => (
                <Badge variant={log.status.toLowerCase() === 'success' ? 'success' : log.status === 'error' ? 'error' : 'warning'} className='text-xs'>
                    {log.status.toUpperCase()}
                </Badge>
            ),
        },
    ]

    return (
        <div className='flex-1 min-h-0 flex flex-col overflow-hidden'>
            <ResponsiveTable
                columns={columns}
                data={pageLogs}
                isLoading={isLoading}
                onRowClick={handleRowClick}
                rowKey={(log) => log.correlationId}
                rowClassName={(log) => log.correlationId === selectedLogId ? 'bg-brand-secondary-500/20' : ''}
                rowRefs={rowRefs}
                enableVirtualization={true}
                estimatedRowHeight={41}
                emptyMessage={
                    <div className='flex text-sm items-center justify-center h-full'>
                        {hasInstanceData === false && pageLogs.length === 0 && !isLoading ? (
                            <div className='flex flex-col items-center justify-center h-full space-y-3 text-center px-4'>
                                <Iconify.Icon icon="tabler:database-off" className='size-12 text-white/30' />
                                <div className='space-y-1'>
                                    <div className='text-white/90 font-semibold'>Welcome to Everstack Logs</div>
                                    <div className='text-white/50 text-xs max-w-md'>
                                        Start sending requests through your gateway to see logs appear here in real-time.
                                    </div>
                                </div>
                            </div>
                        ) : pageLogs.length === 0 ? (
                            isLiveMode ? (
                                !isLoading ? (
                                    <div className='flex items-center justify-center h-full space-x-2'>
                                        <Loader2 className='w-4 h-4 animate-spin text-white/70' />
                                        <span className='text-white/70'>Listening for logs...</span>
                                    </div>
                                ) : (
                                    <div className='flex items-center justify-center h-full space-x-2'>
                                        <Loader2 className='w-4 h-4 animate-spin text-white/70' />
                                        <span className='text-white/70'>Loading logs...</span>
                                    </div>
                                )
                            ) : (
                                isLoading ? (
                                    <div className='flex items-center justify-center h-full space-x-2'>
                                        <Loader2 className='w-4 h-4 animate-spin text-white/70' />
                                        <span className='text-white/70'>Loading logs...</span>
                                    </div>
                                ) : (
                                    <div className='flex items-center justify-center h-full space-x-2'>
                                        <span className='text-white/70'>No logs found for this time range.</span>
                                    </div>
                                )
                            )
                        ) : null}
                    </div>}
                minTableWidth='900px'
                renderRow={(log, columns) =>
                    columns.map((column, colIdx) => (
                        <div
                            key={colIdx}
                            className={`px-4 py-1 flex items-center text-white/90 min-w-0 ${column.className || ''}`}
                        >
                            {column.render ? column.render(log) : null}
                        </div>
                    ))
                }
                onScrollNearEnd={fetchNextPage}
                isLoadingMore={isFetchingMore}
            />
            <Sheet open={isExpanded} onOpenChange={handleSheetClose}>
                <SheetContent side='right' className='min-w-1/2 max-h-[100vh] overflow-y-auto scrollbar-macos'>
                    <SheetHeader className='w-full'>
                        <div className='flex items-center justify-between w-full'>
                            <SheetTitle className='w-full'>
                                <TooltipProvider>
                                    {currentLog && (
                                        <div className='flex items-center justify-between w-full'>
                                            <div className='flex items-center justify-start py-2.5 text-sm text-white font-semibold'>
                                                <div className='flex items-center gap-2 mr-2'>
                                                    <NavigationButtons
                                                        canGoPrevious={canGoPrevious}
                                                        canGoNext={canGoNext}
                                                        onPrevious={handlePrevious}
                                                        onNext={handleNext}
                                                        previousLabel='Previous Log'
                                                        nextLabel='Next Log'
                                                        iconClassName='size-3'
                                                    />
                                                </div>
                                                {currentLog?.correlationId && (
                                                    <Tooltip content={
                                                        <div className='flex items-center gap-2 px-2 py-1'>
                                                            <span className='text-white/90 text-xs'>Copy Log ID</span>
                                                        </div>
                                                    }>
                                                        <div className='flex items-center gap-2'>
                                                            <Badge variant='secondary' className='text-xs rounded-sm py-1.5 cursor-pointer' onClick={() => handleCopy(currentLog.correlationId)}>
                                                                <span className='text-white/90 text-xs'>{currentLog.correlationId}</span>
                                                            </Badge>
                                                            {isCopied && (
                                                                <Check className='size-3 text-green-500' />
                                                            )}
                                                        </div>
                                                    </Tooltip>
                                                )}
                                            </div>
                                            <Tooltip content={
                                                <div className='flex items-center gap-2 px-2 py-1'>
                                                    <span className='text-white/90 text-xs'>View Full Trace</span>
                                                </div>
                                            }>
                                                {currentLog?.correlationId && (
                                                    <Button
                                                        variant='secondary'
                                                        size='sm'
                                                        onClick={handleViewTrace}
                                                        className='flex items-center gap-2 mr-2'
                                                    >
                                                        <ExternalLink className='size-3' />
                                                    </Button>
                                                )}
                                            </Tooltip>
                                        </div>
                                    )}
                                </TooltipProvider>

                            </SheetTitle>
                        </div>
                    </SheetHeader>
                    <SheetBody>
                        {currentLog && (
                            <div className='space-y-4 mt-4'>
                                {/* DEBUG: Function Executions Test */}
                                <div className='p-3 bg-red-500/30 border border-red-500 rounded'>
                                    <p className='text-white font-bold'>DEBUG: functionExecutions = {JSON.stringify(currentLog.functionExecutions?.length ?? 'undefined')}</p>
                                </div>
                                {/* Status Section */}
                                <div className='space-y-2 border-b border-dotted border-white/10 pb-4'>
                                    <h3 className='text-sm font-semibold text-white/80'>Request Details</h3>
                                    <div className='grid grid-cols-3 gap-3 text-sm'>
                                        <div className='space-y-1'>
                                            <div className='text-white/50 text-xs'>Provider</div>
                                            <div className='inline-flex items-center gap-2 bg-brand-main-800/50 border border-brand-main-600/30 rounded-md px-2.5 py-1 w-fit'>
                                                <ProviderDisplay
                                                    providerName={currentLog.provider || 'N/A'}
                                                    isActive={false}
                                                    useImage={true}
                                                />
                                                <span className='text-xs text-white/90 font-medium'>
                                                    {capitalize(currentLog.provider || 'N/A')}
                                                </span>
                                            </div>
                                        </div>
                                        <div className='space-y-1'>
                                            <div className='text-white/50 text-xs'>Model</div>
                                            <div className='text-white/90 text-xs'>
                                                {currentLog.model || 'UNKNOWN'}
                                            </div>
                                        </div>
                                        <div className='space-y-1'>
                                            <div className='text-white/50 text-xs'>Type</div>
                                            <Badge variant='chatType'>
                                                {(() => {
                                                    // If stream is true and it's a chat completion, show ChatStreaming
                                                    if (currentLog.stream && currentLog.commandType === 'ChatCompletion') {
                                                        return getChatTypeLabel(ChatType.CHAT_STREAMING).label
                                                    }
                                                    // Otherwise show the regular type
                                                    return getChatTypeLabel(currentLog.commandType as ChatType).label
                                                })()}
                                            </Badge>
                                        </div>
                                        <div className='space-y-1'>
                                            <div className='text-white/50 text-xs'>Status</div>
                                            <Badge variant={currentLog.status === 'success' ? 'success' : currentLog.status === 'error' ? 'error' : 'warning'}>
                                                {currentLog.status.toUpperCase()}
                                            </Badge>
                                        </div>
                                        <div className='space-y-1'>
                                            <div className='text-white/50 text-xs'>Cost</div>
                                            <div className='text-white/90 font-mono text-sm font-bold'>
                                                {formatCost(currentLog.cost)}
                                            </div>
                                        </div>
                                        <div className='space-y-1'>
                                            <div className='text-white/50 text-xs'>Severity</div>
                                            <div className={cn(currentLog.severity === 'error' ? 'text-red-400' : currentLog.severity === 'warn' ? 'text-yellow-400' : 'text-white/90')}>
                                                {currentLog.severity || 'N/A'}
                                            </div>
                                        </div>
                                    </div>
                                </div>

                                {/* Timings Section */}
                                <div className='space-y-2 border-b border-dotted border-white/10 pb-4'>
                                    <h3 className='text-sm font-semibold text-white/80'>Timings</h3>
                                    <div className='grid grid-cols-3 gap-3 text-sm'>
                                        <div className='space-y-1'>
                                            <div className='text-white/50 text-xs'>Start</div>
                                            <div className='text-white/90 font-mono text-xs'>
                                                {dayjs(currentLog.firstTimestamp).format('YYYY-MM-DD HH:mm:ss') || 'N/A'}
                                            </div>
                                        </div>
                                        <div className='space-y-1'>
                                            <div className='text-white/50 text-xs'>End</div>
                                            <div className='text-white/90 font-mono text-xs'>
                                                {currentLog.timestamp ?
                                                    dayjs(new Date((typeof currentLog.timestamp.seconds === 'bigint' ? safeBigIntToNumber(currentLog.timestamp.seconds) : Number(currentLog.timestamp.seconds)) * 1000).toISOString()).format('YYYY-MM-DD HH:mm:ss')
                                                    : 'N/A'}
                                            </div>
                                        </div>
                                        <div className='space-y-1'>
                                            <div className='text-white/50 text-xs'>Latency</div>
                                            <div className='text-white/90 font-mono'>{formatLatency(currentLog.latencyMs)}</div>
                                        </div>
                                    </div>
                                </div>

                                {/* Token Usage Section */}
                                {currentLog.totalTokens > 0 && (
                                    <div className='space-y-2 border-b border-dotted border-white/10 pb-4'>
                                        <h3 className='text-sm font-semibold text-white/80'>Token Usage</h3>
                                        <div className='grid grid-cols-3 gap-3 text-sm'>
                                            <div>
                                                <div className='text-white/50 text-xs'>Input</div>
                                                <div className='text-white/90 font-mono'>{formatTokens(currentLog.promptTokens)}</div>
                                            </div>
                                            <div>
                                                <div className='text-white/50 text-xs'>Output</div>
                                                <div className='text-white/90 font-mono'>{formatTokens(currentLog.completionTokens)}</div>
                                            </div>
                                            <div className='space-y-1'>
                                                <div className='text-white/50 text-xs'>Total Tokens</div>
                                                <div className='text-white/90 font-mono'>
                                                    {currentLog.totalTokens > 0 ? formatTokens(currentLog.totalTokens) : 'N/A'}
                                                </div>
                                            </div>
                                        </div>
                                    </div>
                                )}

                                {/* Request Journey - Multi-Model Fallback Tracking */}
                                {currentLog.attemptedModels && currentLog.attemptedModels.length > 0 && (
                                    <div className='space-y-2 border-b border-dotted border-white/10 pb-4'>
                                        <h3 className='text-sm font-semibold text-white/80'>Request Journey</h3>
                                        <div className='space-y-2'>

                                            <div className='space-y-1.5'>
                                                <div className='flex items-center gap-2 text-xs'>
                                                    <span className='text-white/50 min-w-[80px]'>Models Tried:</span>
                                                    <span className='text-white/90'>
                                                        {new Set(currentLog.attemptedModels).size} unique model{new Set(currentLog.attemptedModels).size !== 1 ? 's' : ''}
                                                    </span>
                                                </div>
                                                <div className='flex items-center gap-2 text-xs'>
                                                    <span className='text-white/50 min-w-[80px]'>Total Attempts:</span>
                                                    <span className='text-white/90'>{currentLog.attemptCount || 0} (includes retries)</span>
                                                </div>
                                            </div>
                                            <div className='space-y-2'>
                                                <div className='text-xs text-white/50 mb-1.5'>Model Attempts (chronological):</div>
                                                {currentLog.attemptedModels.map((model, idx) => (
                                                    <div key={idx} className='flex items-center gap-2 text-xs bg-white/5 p-2 rounded border border-white/10'>
                                                        <Badge variant='default' className='text-[10px] px-1.5 py-0 min-w-[35px] text-center'>
                                                            #{idx + 1}
                                                        </Badge>
                                                        <span className='text-white/90 font-mono flex-1'>{model}</span>
                                                        {idx === currentLog.attemptedModels.length - 1 && (
                                                            <Badge
                                                                variant={currentLog.status === 'success' ? 'success' : currentLog.status === 'error' ? 'error' : 'warning'}
                                                                className='text-[10px] px-1.5 py-0'
                                                            >
                                                                {currentLog.status === 'success' ? 'SERVED' : currentLog.status === 'error' ? 'FAILED' : 'PENDING'}
                                                            </Badge>
                                                        )}
                                                        {idx < currentLog.attemptedModels.length - 1 && (
                                                            <Badge variant='warning' className='text-[10px] px-1.5 py-0'>
                                                                PENDING
                                                            </Badge>
                                                        )}
                                                    </div>
                                                ))}
                                            </div>
                                        </div>
                                    </div>
                                )}

                                {/* Function Executions Section */}
                                {/* DEBUG: Always show section to test */}
                                <div className='space-y-2 border-b border-dotted border-white/10 pb-4 bg-red-500/20'>
                                    <h3 className='text-sm font-semibold text-white/80'>DEBUG: functionExecutions length = {currentLog.functionExecutions?.length ?? 'undefined'}</h3>
                                </div>
                                {currentLog.functionExecutions && currentLog.functionExecutions.length > 0 && (
                                    <div className='space-y-2 border-b border-dotted border-white/10 pb-4'>
                                        <h3 className='text-sm font-semibold text-white/80'>Function Executions</h3>
                                        <div className='space-y-2'>
                                            {currentLog.functionExecutions.map((exec: FunctionExecution, idx: number) => (
                                                <Collapsible key={idx}>
                                                    <div className='bg-white/5 rounded border border-white/10'>
                                                        <CollapsibleTrigger className='w-full'>
                                                            <div className='flex items-center justify-between p-3 cursor-pointer hover:bg-white/5'>
                                                                <div className='flex items-center gap-2'>
                                                                    <Badge
                                                                        variant={exec.success ? 'success' : 'error'}
                                                                        className='text-[10px] px-1.5 py-0'
                                                                    >
                                                                        {exec.executionMode?.toUpperCase() || 'COLD'}
                                                                    </Badge>
                                                                    <span className='text-sm text-white/90 font-mono'>
                                                                        {exec.functionName || exec.functionId}
                                                                    </span>
                                                                </div>
                                                                <div className='flex items-center gap-3 text-xs text-white/50'>
                                                                    <span>{exec.runtime}</span>
                                                                    <span>{exec.durationMs}ms</span>
                                                                    <Iconify.Icon icon="tabler:chevron-down" className='size-4' />
                                                                </div>
                                                            </div>
                                                        </CollapsibleTrigger>
                                                        <CollapsibleContent>
                                                            <div className='px-3 pb-3 space-y-3 border-t border-white/10'>
                                                                {/* Execution Details */}
                                                                <div className='grid grid-cols-4 gap-2 pt-3 text-xs'>
                                                                    <div>
                                                                        <div className='text-white/50'>Backend</div>
                                                                        <div className='text-white/90'>{exec.backend || 'docker'}</div>
                                                                    </div>
                                                                    <div>
                                                                        <div className='text-white/50'>Runtime</div>
                                                                        <div className='text-white/90'>{exec.runtime}</div>
                                                                    </div>
                                                                    <div>
                                                                        <div className='text-white/50'>Duration</div>
                                                                        <div className='text-white/90 font-mono'>{exec.durationMs}ms</div>
                                                                    </div>
                                                                    <div>
                                                                        <div className='text-white/50'>Status</div>
                                                                        <Badge variant={exec.success ? 'success' : 'error'} className='text-[10px]'>
                                                                            {exec.success ? 'SUCCESS' : 'FAILED'}
                                                                        </Badge>
                                                                    </div>
                                                                </div>

                                                                {/* Error */}
                                                                {exec.error && (
                                                                    <div>
                                                                        <div className='text-xs text-white/50 mb-1'>Error ({exec.errorType || 'runtime'})</div>
                                                                        <pre className='text-xs text-red-400 bg-red-500/10 p-2 rounded border border-red-500/20 overflow-x-auto max-h-24 scrollbar-macos'>
                                                                            {exec.error}
                                                                        </pre>
                                                                    </div>
                                                                )}

                                                                {/* Stdout */}
                                                                {exec.stdout && (
                                                                    <div>
                                                                        <div className='text-xs text-white/50 mb-1'>stdout</div>
                                                                        <pre className='text-xs text-white/80 bg-white/5 p-2 rounded border border-white/10 overflow-x-auto max-h-32 scrollbar-macos whitespace-pre-wrap'>
                                                                            {exec.stdout}
                                                                        </pre>
                                                                    </div>
                                                                )}

                                                                {/* Stderr */}
                                                                {exec.stderr && (
                                                                    <div>
                                                                        <div className='text-xs text-white/50 mb-1'>stderr</div>
                                                                        <pre className='text-xs text-yellow-400 bg-yellow-500/10 p-2 rounded border border-yellow-500/20 overflow-x-auto max-h-32 scrollbar-macos whitespace-pre-wrap'>
                                                                            {exec.stderr}
                                                                        </pre>
                                                                    </div>
                                                                )}
                                                            </div>
                                                        </CollapsibleContent>
                                                    </div>
                                                </Collapsible>
                                            ))}
                                        </div>
                                    </div>
                                )}

                                {/* Trace Information */}
                                {(currentLog.traceId || currentLog.correlationId) && (
                                    <div className='space-y-2 border-b border-dotted border-white/10 pb-4'>
                                        <div className='flex items-center justify-between'>
                                            <h3 className='text-sm font-semibold text-white/80'>Trace Information</h3>

                                        </div>
                                        <div className='space-y-2 text-sm'>
                                            {currentLog.traceId && (
                                                <div>
                                                    <div className='text-white/50 text-xs'>Trace ID</div>
                                                    <div className='text-white/90 font-mono text-xs break-all'>{currentLog.traceId}</div>
                                                </div>
                                            )}
                                            {currentLog.spanId && (
                                                <div>
                                                    <div className='text-white/50 text-xs'>Span ID</div>
                                                    <div className='text-white/90 font-mono text-xs break-all'>{currentLog.spanId}</div>
                                                </div>
                                            )}
                                            {currentLog.correlationId && (
                                                <div>
                                                    <div className='text-white/50 text-xs'>Correlation ID</div>
                                                    <div className='text-white/90 font-mono text-xs break-all'>{currentLog.correlationId}</div>
                                                </div>
                                            )}
                                        </div>
                                    </div>
                                )}

                                {/* Request Input */}
                                {currentLog.requestText && (
                                    <div className='space-y-2'>
                                        <h3 className='text-sm font-semibold text-white/80'>
                                            {currentLog.commandType === 'Embeddings' || currentLog.commandType === 'ProcessEmbedding'
                                                ? 'Input Text'
                                                : 'User Message'}
                                        </h3>
                                        <div className='text-sm text-white/90 bg-white/5 p-3 rounded border border-white/10 whitespace-pre-wrap'>
                                            {currentLog.requestText}
                                        </div>
                                    </div>
                                )}

                                {/* Response / Error */}
                                {currentLog.responseText && (
                                    <div className='space-y-2'>
                                        <h3 className='text-sm font-semibold text-white/80'>
                                            {currentLog.status === 'error'
                                                ? 'Error'
                                                : (currentLog.commandType === 'Embeddings' || currentLog.commandType === 'ProcessEmbedding'
                                                    ? 'Embedding Output'
                                                    : 'Chat Response')}
                                        </h3>
                                        <div className={`text-sm prose prose-invert max-w-none w-full whitespace-pre-wrap p-3 max-h-[200px] overflow-y-auto scrollbar-macos rounded border ${currentLog.status === 'error'
                                            ? 'text-red-400 bg-red-500/10 border-red-500/20'
                                            : 'text-white/90 bg-white/5 border-white/10'
                                            }`}>
                                            {currentLog.responseText}
                                        </div>
                                    </div>
                                )}
                            </div>
                        )}
                    </SheetBody>
                </SheetContent>
            </Sheet >
        </div>
    )
}

