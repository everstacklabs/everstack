import { TraceGrid } from './trace-grid'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import type { CustomColumnDef } from '@everstack/proto/everstack/traces/v1/traces_service_pb'
import { Iconify, Loader2, ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'
import { lazy, Suspense, startTransition, useState, useRef, useEffect } from 'react'
import type { ReactNode } from 'react'
import { Check, AlertCircle, GitCompare, X } from 'lucide-react'
import { Link } from '@tanstack/react-router'
import { Route } from '@/routes/observability/traces'
import { TIME_RANGE_LABELS } from '@/lib/time-ranges'
import type { TimeRangePreset } from '@/stores/logs-store'
import { ESQL_MANAGED_KEYS } from '@/utils/esql'
import { NavigationButtons } from '../common/navigation-buttons'
import { useKeyboardKeys } from '@/hooks/use-keyboard-key'
import { useQuery } from '@tanstack/react-query'
import { getTrace, listCustomColumns } from '@/server/traces'
import { CUSTOM_COLUMNS_QUERY_KEY } from './trace-setup'
import { TraceSheetSkeleton } from './trace-sheet-skeleton'
import { cn } from '@everstack/utils/functions/cn'

const { Badge, Tooltip, TooltipProvider } = ui
const TraceSheet = lazy(() => import('./trace-sheet').then((module) => ({ default: module.TraceSheet })))

const RANGE_ORDER: TimeRangePreset[] = ['15m', '6h', '12h', '24h', '3d', '7d', '14d', '30d', '90d']

/**
 * Empty state shown when active filters match nothing in the current window.
 * Offers to widen the time range in one click, since the match may simply be
 * outside the range (the common "I searched an id that exists elsewhere" case).
 */
function SearchEmptyState({
    currentRange,
    onWiden,
}: {
    currentRange: string
    onWiden: (range: TimeRangePreset) => void
}) {
    const curIdx = RANGE_ORDER.indexOf(currentRange as TimeRangePreset)
    const wider = (['30d', '90d'] as TimeRangePreset[]).filter(
        (r) => RANGE_ORDER.indexOf(r) > curIdx,
    )
    const rangeLabel = TIME_RANGE_LABELS[currentRange as TimeRangePreset] ?? 'this range'
    return (
        <div className='flex flex-col items-center justify-center space-y-3 text-center px-4'>
            <Iconify.Icon icon='tabler:search-off' className='size-10 text-brand-main-50 light:text-black' />
            <div className='space-y-1'>
                <div className='text-brand-main-50 font-semibold light:text-black'>No matches in {rangeLabel.replace('Last ', 'the last ')}</div>
                <div className='text-brand-main-50 text-sm max-w-md light:text-black'>
                    Your filters match no traces in this window. The trace you want may be further back.
                </div>
            </div>
            {wider.length > 0 && (
                <div className='flex items-center gap-2 pt-1'>
                    {wider.map((r) => (
                        <button
                            key={r}
                            type='button'
                            onClick={() => onWiden(r)}
                            className='rounded border border-brand-main-600 bg-brand-main-800/60 px-3 py-1.5 text-sm text-brand-main-50 transition-colors hover:border-brand-secondary-500/40 hover:text-brand-main-50 light:bg-black/5 light:text-black'
                        >
                            Search {(TIME_RANGE_LABELS[r] ?? r).replace('Last ', '')}
                        </button>
                    ))}
                </div>
            )}
        </div>
    )
}

// Stable empty reference so the useQuery fallback does not create a new array
// each render (would churn downstream memoization). See the Zustand-selector rule.
const EMPTY_CUSTOM_COLUMNS: CustomColumnDef[] = []

const TRACE_SHEET_WORKSPACE_DELAY_MS = 120
const NAV_KEYS = ['ArrowUp', 'ArrowDown', 'k', 'j']

function useTraceSheetWorkspaceReady(open: boolean, traceId?: string): boolean {
    const [ready, setReady] = useState(false)
    const wasOpenRef = useRef(false)

    useEffect(() => {
        if (!open || !traceId) {
            wasOpenRef.current = false
            setReady(false)
            return
        }

        if (wasOpenRef.current) {
            setReady(true)
            return
        }

        wasOpenRef.current = true
        setReady(false)

        if (typeof window === 'undefined') {
            setReady(true)
            return
        }

        let timeoutId = 0
        const frameId = window.requestAnimationFrame(() => {
            timeoutId = window.setTimeout(() => setReady(true), TRACE_SHEET_WORKSPACE_DELAY_MS)
        })

        return () => {
            window.cancelAnimationFrame(frameId)
            if (timeoutId) window.clearTimeout(timeoutId)
        }
    }, [open, traceId])

    return ready
}

function TraceSheetOpeningState({ label = 'Opening trace' }: { label?: string }) {
    return <TraceSheetSkeleton label={label} />
}

function TraceSidePanel({
    open,
    onClose,
    header,
    children,
}: {
    open: boolean
    onClose: () => void
    header: ReactNode
    children: ReactNode
}) {
    const [mounted, setMounted] = useState(open)

    useEffect(() => {
        if (open) {
            setMounted(true)
            return
        }

        const timeout = window.setTimeout(() => setMounted(false), 100)
        return () => window.clearTimeout(timeout)
    }, [open])

    useEffect(() => {
        if (!open) return
        const handleKeyDown = (event: KeyboardEvent) => {
            if (event.key === 'Escape') onClose()
        }
        window.addEventListener('keydown', handleKeyDown)
        return () => window.removeEventListener('keydown', handleKeyDown)
    }, [onClose, open])

    if (!mounted) return null

    return (
        <div
            data-slot="trace-details-overlay"
            className={cn(
                'fixed inset-0 z-50',
                open ? 'pointer-events-auto' : 'pointer-events-none',
            )}
        >
            <button
                type="button"
                aria-label="Close trace details"
                className={cn(
                    'absolute inset-0 bg-black/25 transition-opacity duration-75',
                    open ? 'opacity-100' : 'opacity-0',
                )}
                onClick={onClose}
            />
            <aside
                data-slot="trace-details-panel"
                role="dialog"
                aria-modal="false"
                aria-label="Trace details"
                className={cn(
                    'absolute inset-y-0 right-0 flex w-[82vw] flex-col overflow-hidden border-l border-brand-main-600 bg-brand-main-700 text-brand-main-50 antialiased shadow-[-24px_0_50px_-32px_rgba(0,0,0,0.95)] transition-transform duration-100 ease-out light:border-border light:bg-background light:text-foreground',
                    open ? 'translate-x-0 [will-change:auto]' : 'translate-x-full will-change-transform',
                )}
                onClick={(event) => event.stopPropagation()}
            >
                <TooltipProvider>
                    <div data-slot="trace-details-panel-header" className="flex min-h-10 items-center justify-between border-b border-brand-main-500 px-3 light:border-border">
                        <div className="flex min-w-0 flex-1">{header}</div>
                        <button
                            data-slot="trace-details-close"
                            type="button"
                            aria-label="Close trace details"
                            className="z-10 rounded-sm p-1 opacity-70 transition-opacity hover:bg-white/10 hover:opacity-100 focus:outline-none focus:ring-0 light:text-muted-foreground light:hover:bg-black/10 light:hover:text-foreground"
                            onClick={onClose}
                        >
                            <X className="size-4" />
                        </button>
                    </div>
                    {children}
                </TooltipProvider>
            </aside>
        </div>
    )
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
    const search = Route.useSearch()
    const hasActiveFilters =
        Boolean(search.q) || ESQL_MANAGED_KEYS.some((k) => Boolean((search as Record<string, unknown>)[k]))
    const selectedTraceId = selectedTraceIdProp || null
    const isExpanded = !!selectedTraceId
    const [isCopied, setIsCopied] = useState(false)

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
    const isTraceWorkspaceReady = useTraceSheetWorkspaceReady(isExpanded, currentTrace?.traceId || selectedTraceId || undefined)

    // Navigation helpers
    const currentIndex = selectedTraceId
        ? pageTraces.findIndex(trace => trace.traceId === selectedTraceId)
        : -1

    const canGoPrevious = currentIndex > 0
    const canGoNext = currentIndex >= 0 && currentIndex < pageTraces.length - 1

    const handlePrevious = () => {
        if (canGoPrevious) {
            startTransition(() => {
                navigate({
                    search: (prev) => ({
                        ...prev,
                        trace: pageTraces[currentIndex - 1].traceId
                    })
                })
            })
        }
    }

    const handleNext = () => {
        if (canGoNext) {
            startTransition(() => {
                navigate({
                    search: (prev) => ({
                        ...prev,
                        trace: pageTraces[currentIndex + 1].traceId
                    })
                })
            })
        }
    }

    const handleSheetClose = () => {
        startTransition(() => {
            navigate({
                search: (prev) => ({
                    ...prev,
                    trace: undefined,
                    span: undefined,
                })
            })
        })
    }

    const handleRowClick = (trace: Trace) => {
        startTransition(() => {
            navigate({
                search: (prev) => ({
                    ...prev,
                    trace: trace.traceId
                })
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
    // Previous / next trace while the details are open; never while typing.
    useKeyboardKeys(
        NAV_KEYS,
        (key, event) => {
            const el = event.target as HTMLElement | null
            if (el && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT' || el.isContentEditable)) return
            if (event.metaKey || event.ctrlKey || event.altKey) return
            event.preventDefault()
            if (key === 'ArrowUp' || key === 'k') handlePrevious()
            else handleNext()
        },
        { enabled: isExpanded },
    )


    return (
        <div className='flex min-h-0 flex-1 flex-col antialiased'>
            <TraceGrid
                traces={pageTraces}
                customColumns={customColumnDefs}
                selectedId={selectedTraceId}
                onSelect={handleRowClick}
                onNearEnd={fetchNextPage}
                isFetchingMore={isFetchingMore}
                placeholder={
                    isLoading ? (
                        <div className='flex items-center gap-2 text-sm text-brand-main-300'>
                            <Loader2 className='size-4 animate-spin' />
                            Loading traces…
                        </div>
                    ) : (
                    <div className='flex text-sm items-center justify-center'>
                        {/* State 1: Error State */}
                        {error ? (
                            <div className='flex flex-col items-center justify-center space-y-3 text-center px-4'>
                                <AlertCircle className='size-12 text-danger' />
                                <div className='space-y-1'>
                                    <div className='text-brand-main-50 font-semibold light:text-black'>Error Loading Traces</div>
                                    <div className='text-brand-main-50 text-sm max-w-md light:text-black'>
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
                                    <h3 className='text-base font-medium text-brand-main-50 mb-2 light:text-brand-main-50'>Welcome to Everstack Traces</h3>
                                    <p className='text-sm text-brand-main-50 max-w-sm text-center leading-relaxed mb-4 light:text-black'>
                                        Start sending requests through your gateway to see traces appear here in real-time.
                                    </p>
                                    <div className='p-3 bg-brand-main-900/50 rounded-lg border border-brand-main-600/30 max-w-lg'>
                                        <div className='text-brand-main-50 text-sm text-left space-y-2 light:text-black'>
                                            <div className='font-semibold text-brand-main-50 light:text-black'>Getting Started:</div>
                                            <ol className='list-decimal list-inside space-y-1 text-brand-main-50 light:text-black'>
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
                                    ) : hasActiveFilters ? (
                                        <SearchEmptyState
                                            currentRange={(search.range as string) || '7d'}
                                            onWiden={(range) =>
                                                navigate({
                                                    search: (prev) => ({
                                                        ...prev,
                                                        range,
                                                        from: undefined,
                                                        to: undefined,
                                                        live: 'false',
                                                    }),
                                                    replace: true,
                                                })
                                            }
                                        />
                                    ) : (
                                        <div className='flex flex-col items-center justify-center space-y-3 text-center px-4'>
                                            <Iconify.Icon icon="tabler:search-off" className='size-10 text-brand-main-50 light:text-black' />
                                            <div className='space-y-1'>
                                                <div className='text-brand-main-50 font-semibold light:text-black'>No traces found</div>
                                                <div className='text-brand-main-50 text-sm max-w-md light:text-black'>
                                                    No traces found for the selected time range.
                                                </div>
                                            </div>
                                        </div>
                                    )
                                ) : null}
                    </div>
                    )
                }
            />
            <TraceSidePanel
                open={isExpanded}
                onClose={handleSheetClose}
                header={(
                    <div className='flex min-w-0 items-center mr-2'>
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
                            <div className='flex min-w-0 items-center justify-start gap-2 py-2 text-brand-main-50 font-semibold light:text-brand-main-50'>
                                <Tooltip content={
                                    <div className='flex items-center gap-2 px-2 py-1'>
                                        <span className='text-brand-main-50 text-sm light:text-black'>Copy Trace ID</span>
                                    </div>
                                }>
                                    <Badge variant='secondary' className='text-sm rounded-sm py-1.5' onClick={() => handleCopy(selectedTraceId)}>
                                        <span className='text-brand-main-50 text-sm light:text-black'>{selectedTraceId}</span>
                                    </Badge>
                                </Tooltip>
                                {isCopied && (
                                    <div>
                                        <Check className='size-3 text-success' />
                                    </div>
                                )}
                                <Link
                                    to="/observability/traces/compare"
                                    search={{ a: selectedTraceId }}
                                    className="inline-flex items-center gap-1 text-xs font-normal text-brand-main-50 hover:text-brand-secondary-300 border border-brand-main-500 rounded px-2 py-0.5 transition-colors light:text-black"
                                    title="Compare this trace with another"
                                >
                                    <GitCompare className="h-3 w-3" />
                                    Compare
                                </Link>
                            </div>
                        )}
                    </div>
                )}
            >
                <div className="flex min-h-0 flex-1 flex-col">
                    {isLoadingTrace && shouldFetchTrace ? (
                        <TraceSheetSkeleton label="Loading trace" />
                    ) : currentTrace ? (
                        isTraceWorkspaceReady ? (
                            <Suspense fallback={<TraceSheetOpeningState label="Loading trace workspace" />}>
                                <TraceSheet
                                    trace={currentTrace}
                                    traces={pageTraces}
                                />
                            </Suspense>
                        ) : (
                            <TraceSheetOpeningState />
                        )
                    ) : selectedTraceId ? (
                        <div className="flex h-64 items-center justify-center">
                            <div className="flex flex-col items-center gap-2 text-center px-4">
                                <Iconify.Icon icon="tabler:alert-circle" className="size-12 text-brand-main-50 light:text-black" />
                                <div className="text-brand-main-50 font-semibold light:text-black">Trace not found</div>
                                <div className="text-brand-main-50 text-sm light:text-black">
                                    Trace ID: <span className="">{selectedTraceId}</span>
                                </div>
                            </div>
                        </div>
                    ) : null}
                </div>
            </TraceSidePanel>
        </div>
    )
}
