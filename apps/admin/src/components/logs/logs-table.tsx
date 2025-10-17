import { ChatType, getChatTypeLabel } from '@/lib/chat-type'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { type RequestLog } from '@everstack/proto/everstack/logs/v1/logs_pb'
import { Copy, Loader2, ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'
import dayjs from 'dayjs'
import relativeTime from 'dayjs/plugin/relativeTime'
import { useState } from 'react'
import { ProviderDisplay } from '../providers/provider-icon'
import { cn } from '@everstack/utils/functions/cn'

dayjs.extend(relativeTime)

const { Sheet, SheetContent, SheetTitle, TableCell, Badge } = ui

// Format timestamp to relative time
function formatTimestamp(timestamp: any): string {
    if (!timestamp) return 'N/A'
    // Handle protobuf Timestamp type (has .seconds property)
    const date = timestamp.seconds ? new Date(Number(timestamp.seconds) * 1000) : new Date(timestamp)
    return dayjs(date).fromNow()
}

// Format milliseconds to human-readable
function formatLatency(ms: number | bigint): string {
    const num = typeof ms === 'bigint' ? Number(ms) : ms
    if (num < 1000) return `${num}ms`
    return `${(num / 1000).toFixed(2)}s`
}

// Format tokens with comma separators
function formatTokens(tokens: number | bigint): string {
    const num = typeof tokens === 'bigint' ? Number(tokens) : tokens
    return num.toLocaleString()
}

// Format cost in USD
function formatCost(cost: number): string {
    return `$${cost.toFixed(4)}`
}

export const LogsTable = ({ pageLogs, isLoading, isLiveMode }: { pageLogs: RequestLog[], isLoading?: boolean, isLiveMode?: boolean }) => {
    const [isExpanded, setIsExpanded] = useState(false)
    const [selectedLogId, setSelectedLogId] = useState<string | null>(null)

    // Find the current log from pageLogs (always gets latest data)
    const currentLog = selectedLogId
        ? pageLogs.find(log => log.correlationId === selectedLogId) ?? null
        : null

    const handleSheetClose = () => {
        setIsExpanded(false)
        setSelectedLogId(null)
    }

    const handleRowClick = (log: RequestLog) => {
        setSelectedLogId(log.correlationId)
        setIsExpanded(true)
    }

    const handleCopy = async (text: string) => {
        await copyToClipboard(text)
        toast.success(`${text} copied to clipboard`)
    }

    const columns: ColumnConfig[] = [
        {
            header: 'Time',
            width: 'minmax(120px, 0.8fr)',
            render: (log: RequestLog) => (
                <span className='text-sm text-white/70'>
                    {formatTimestamp(log.timestamp)}
                </span>
            ),
        },

        {
            header: 'Provider',
            width: 'minmax(100px, 0.7fr)',
            render: (log: RequestLog) => (
                <div className='text-white/90 border border-white/10 rounded-sm px-2 py-1 flex items-center gap-2'>
                    <div className='size-4 flex items-center justify-center'>
                        <ProviderDisplay isActive={log.status === 'success'} providerName={log.provider || 'N/A'} />
                    </div>
                    <div className={cn('text-white/90 text-xs')}>
                        {log.provider.toUpperCase() || 'UNKNOWN'}
                    </div>
                </div>
            ),
        },
        {
            header: 'Model',
            width: 'minmax(150px, 1fr)',
            render: (log: RequestLog) => (
                <div className='flex items-center gap-2'>
                    <span className='break-words text-sm'>{log.servedModel || log.model || 'N/A'}</span>
                    {log.fallbackOccurred && (
                        <Badge variant='warning' className='text-[10px] px-1.5 py-0'>
                            FALLBACK
                        </Badge>
                    )}
                </div>
            ),
        },
        {
            header: 'Latency',
            width: 'minmax(80px, 0.5fr)',
            render: (log: RequestLog) => (
                <span className='font-mono text-sm'>{formatLatency(log.latencyMs)}</span>
            ),
        },
        {
            header: 'Tokens',
            width: 'minmax(80px, 0.6fr)',
            render: (log: RequestLog) => (
                <span className='font-mono text-sm'>
                    {log.totalTokens > 0 ? formatTokens(log.totalTokens) : '-'}
                </span>
            ),
        },
        {
            header: 'Cost',
            width: 'minmax(80px, 0.6fr)',
            render: (log: RequestLog) => (
                <span className='font-mono text-sm'>
                    {log.cost > 0 ? formatCost(log.cost) : '-'}
                </span>
            ),
        },
        {
            header: 'Status',
            width: 'minmax(80px, 0.5fr)',
            render: (log: RequestLog) => (
                <Badge variant={log.status.toLowerCase() === 'success' ? 'success' : log.status === 'error' ? 'error' : 'warning'} className='text-xs'>
                    {log.status.toUpperCase()}
                </Badge>
            ),
        },
    ]

    return (
        <>
            <ResponsiveTable
                columns={columns}
                data={pageLogs}
                isLoading={isLoading}
                onRowClick={handleRowClick}
                emptyMessage={
                    <div className='flex items-center justify-center h-full'>
                        {isLiveMode && !isLoading && pageLogs.length === 0 ? <div className='flex items-center justify-center h-full space-x-2'>
                            <Loader2 className='w-4 h-4 animate-spin text-white/70' />
                            <span className='text-white/70'>Waiting for logs...</span>
                        </div> : pageLogs.length === 0 && !isLoading && <div className='flex items-center justify-center h-full space-x-2'>
                            <span className='text-white/70'>No logs found.</span>
                        </div>}
                    </div>}
                minTableWidth='900px'
                renderRow={(log, columns) => (
                    <>
                        {columns.map((column, colIdx) => (
                            <TableCell
                                key={colIdx}
                                className={`px-4 flex items-center text-white/90 min-w-0 ${column.className || ''}`}
                            >
                                {column.render ? column.render(log) : null}
                            </TableCell>
                        ))}
                    </>
                )}
            />
            <Sheet open={isExpanded} onOpenChange={handleSheetClose}>
                <SheetContent side='right' className='min-w-[600px] max-h-[100vh] overflow-y-auto scrollbar-macos'>
                    <SheetTitle>
                        {currentLog && (
                            <>
                                <div className='flex items-center justify-start gap-2 text-lg text-white font-semibold -mt-2'>
                                    <div className='text-white/90 flex items-center gap-2 -ml-0.5'>
                                        <div className='border border-white/10 rounded-sm px-2 py-1 flex items-center gap-2'>
                                            <div className='size-4 flex items-center justify-center'>
                                                <ProviderDisplay isActive={currentLog.status === 'success'} providerName={currentLog.provider || 'UNKNOWN'} />
                                            </div>
                                            <div className='text-white/90 text-xs'>
                                                {currentLog.provider.toUpperCase() || 'UNKNOWN'}
                                            </div>
                                        </div>
                                        <div className='text-white/40 text-xs before:content-["|"] before:mb-0.5 before:text-white/40 before:mr-1.5 after:content-["|"] after:mb-0.5 after:text-white/40 after:ml-2'>
                                            {currentLog.servedModel || currentLog.model || 'N/A'}
                                            {currentLog.fallbackOccurred && (
                                                <span className='text-yellow-400'> (fallback)</span>
                                            )}
                                        </div>
                                        <span className='text-sm text-white/90'>
                                            {formatCost(currentLog.cost)}
                                        </span>
                                        <Badge className='ml-2' variant={currentLog.status === 'success' ? 'success' : currentLog.status === 'error' ? 'error' : 'warning'}>
                                            {currentLog.status.toUpperCase()}
                                        </Badge>
                                        {/* {currentLog.stream && (
                                            <Badge className='ml-2' variant='default'>
                                                STREAM
                                            </Badge>
                                        )} */}
                                    </div>
                                </div>
                                <div className='flex items-center justify-start gap-2'>
                                    <div className='text-xs text-white/70 mt-1'>
                                        {formatTimestamp(currentLog.timestamp)}
                                    </div>
                                </div>
                            </>
                        )}
                    </SheetTitle>
                    {currentLog && (
                        <div className='space-y-4 mt-4'>
                            {/* Status Section */}
                            <div className='space-y-2 border-b border-dotted border-white/10 pb-4'>
                                <h3 className='text-sm font-semibold text-white/80'>Request Details</h3>
                                <div className='grid grid-cols-3 gap-3 text-sm'>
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
                                        <div className='text-white/50 text-xs'>Correlation ID</div>
                                        <div className='text-white/90 flex items-center gap-2'>
                                            {currentLog.correlationId || 'N/A'}
                                            <Copy
                                                className='text-white/90 size-4 cursor-pointer'
                                                onClick={() => handleCopy(currentLog.correlationId)}
                                            />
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
                                                dayjs(new Date(Number(currentLog.timestamp.seconds) * 1000).toISOString()).format('YYYY-MM-DD HH:mm:ss')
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

                            {/* Trace Information */}
                            {currentLog.traceId && (
                                <div className='space-y-2 border-b border-dotted border-white/10 pb-4'>
                                    <h3 className='text-sm font-semibold text-white/80'>Trace Information</h3>
                                    <div className='space-y-2 text-sm'>
                                        <div>
                                            <div className='text-white/50 text-xs'>Trace ID</div>
                                            <div className='text-white/90 font-mono text-xs break-all'>{currentLog.traceId}</div>
                                        </div>
                                        {currentLog.spanId && (
                                            <div>
                                                <div className='text-white/50 text-xs'>Span ID</div>
                                                <div className='text-white/90 font-mono text-xs break-all'>{currentLog.spanId}</div>
                                            </div>
                                        )}
                                    </div>
                                </div>
                            )}

                            {/* Request Input */}
                            {currentLog.requestText && (
                                <div className='space-y-2'>
                                    <h3 className='text-sm font-semibold text-white/80'>User Message</h3>
                                    <div className='text-sm text-white/90 bg-white/5 p-3 rounded border border-white/10 whitespace-pre-wrap'>
                                        {currentLog.requestText}
                                    </div>
                                </div>
                            )}

                            {/* Response / Error */}
                            {currentLog.responseText && (
                                <div className='space-y-2'>
                                    <h3 className='text-sm font-semibold text-white/80'>
                                        {currentLog.status === 'error' ? 'Error' : 'Chat Response'}
                                    </h3>
                                    <div className={`text-sm prose whitespace-pre-wrap p-3 max-h-[200px] overflow-y-auto scrollbar-macos rounded border ${currentLog.status === 'error'
                                        ? 'text-red-400 bg-red-500/10 border-red-500/20'
                                        : 'text-white/90 bg-white/5 border-white/10'
                                        }`}>
                                        {currentLog.responseText}
                                    </div>
                                </div>
                            )}
                        </div>
                    )}
                </SheetContent>
            </Sheet>
        </>
    )
}

