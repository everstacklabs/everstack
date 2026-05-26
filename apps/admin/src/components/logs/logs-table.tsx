import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { type RequestLog } from '@everstacklabs/proto/everstack/logs/v1/logs_pb'
import { Iconify, Loader2, ui } from '@everstacklabs/ui'
import { formatRelativeTime } from '@everstacklabs/utils/functions/datetime'
import { useRef, useEffect } from 'react'
import { ProviderDisplay } from '../providers/provider-icon'
import { capitalize } from '@everstacklabs/utils/functions/capitalize'
import { Route } from '@/routes/observability/logs'
import { useKeyboardKeys } from '@/hooks/use-keyboard-key'
import { safeBigIntToNumber } from '@/utils/trace-formatters'
import { LogDetailSheet } from './log-detail-sheet'

const { Badge } = ui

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
    isFetchingMore?: boolean,
}) => {
    const navigate = Route.useNavigate()
    const selectedLogId = selectedLogIdProp || null
    const isExpanded = !!selectedLogId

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
                <div className='inline-flex items-center gap-2 bg-brand-main-800/50 border border-brand-main-600/30 rounded-md px-2.5 w-fit'>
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
                            <div className='flex flex-col items-center justify-center'>
                                <div className='relative mb-6'>
                                    <div className='absolute inset-0 bg-brand-secondary-500/20 rounded-full blur-xl' />
                                    <div className='relative rounded-xl border border-brand-main-600 bg-brand-main-800/80 p-4'>
                                        <Iconify.Icon icon='tabler:logs' className='size-8 text-brand-secondary-400' />
                                    </div>
                                </div>
                                <h3 className='text-base font-medium text-white mb-2'>Welcome to Everstack Logs</h3>
                                <p className='text-sm text-white/50 max-w-sm text-center leading-relaxed'>
                                    Start sending requests through your gateway to see logs appear here in real-time.
                                </p>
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
            <LogDetailSheet
                log={currentLog}
                open={isExpanded}
                onClose={handleSheetClose}
                onPrevious={handlePrevious}
                onNext={handleNext}
                canGoPrevious={canGoPrevious}
                canGoNext={canGoNext}
            />
        </div>
    )
}
