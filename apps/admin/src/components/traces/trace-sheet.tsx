import { Iconify, ui } from '@everstack/ui'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { useEffect, useRef, useState } from 'react'
import { ChevronRight, Search } from 'lucide-react'
import { TraceTreeView, type TraceTreeViewRef } from './trace-tree-view'
import { TraceTimeline } from './trace-timeline'
import { TraceWaterfall } from './trace-waterfall'
import { TraceOverview } from './trace-overview'
import { InputWithIcon } from '@everstack/ui/components'
import { Route } from '@/routes/observability/traces'
import { cn } from '@everstack/utils/functions/cn'
import { useTracesStore } from '@/stores/traces-store'
import { motion, AnimatePresence } from 'framer-motion'
import { useQuery } from '@tanstack/react-query'
import { getTraceByID } from '@/server/traces'

const { ResizablePanel, ResizablePanelGroup, ResizableHandle, Switch, Label, Popover, PopoverContent, PopoverTrigger, Tooltip, TooltipProvider, Button } = ui

interface ImperativePanelHandle {
    collapse: () => void
    expand: () => void
    resize: (size: number) => void
    getSize: () => number
    isCollapsed: () => boolean
    isExpanded: () => boolean
    getId: () => string
}

interface TraceSheetProps {
    trace: Trace
    traces: Trace[]
}

export function TraceSheet({ trace }: TraceSheetProps) {
    const search = Route.useSearch()
    const navigate = Route.useNavigate()
    const selectedSpanId = search.span as string | undefined
    const isCollapsed = search.panelCollapsed === 'true'
    const isAllExpanded = search.treeExpanded !== 'false' // Default to true
    const view = (search.view as 'timeline' | 'waterfall' | undefined) ?? (search.timeline === 'true' ? 'timeline' : undefined)
    const showTimeline = view === 'timeline'
    const showWaterfall = view === 'waterfall'
    const { showMetadata, showDuration, setShowMetadata, setShowDuration } = useTracesStore()
    const leftPanelRef = useRef<HTMLDivElement | null>(null)
    const panelRef = useRef<ImperativePanelHandle>(null)
    const panelElementRef = useRef<HTMLDivElement>(null)
    const treeViewRef = useRef<TraceTreeViewRef>(null)
    const [hoveredSpanId, setHoveredSpanId] = useState<string | undefined>(undefined)
    const [layoutVersion, setLayoutVersion] = useState(0)

    // Fetch spans to get selected span details
    const { data: spans } = useQuery({
        queryKey: ['trace-spans', trace.traceId],
        queryFn: () => getTraceByID(trace.traceId),
        enabled: !!trace.traceId,
    })

    // Find the selected span
    const selectedSpan = selectedSpanId ? spans?.find(s => s.spanId === selectedSpanId) : undefined

    useEffect(() => {
        if (!leftPanelRef.current) return
        const el = leftPanelRef.current
        const ro = new ResizeObserver((entries) => {
            for (const entry of entries) {
                const width = entry.contentRect.width
                const shouldBeCollapsed = width <= 30
                if (shouldBeCollapsed !== isCollapsed) {
                    navigate({
                        search: (prev) => ({
                            ...prev,
                            panelCollapsed: shouldBeCollapsed ? 'true' : undefined,
                        }),
                        replace: true,
                    })
                }
            }
        })
        ro.observe(el)
        return () => ro.disconnect()
    }, [isCollapsed, navigate])

    // Check if all nodes are expanded and sync to URL
    useEffect(() => {
        if (!treeViewRef.current) return
        const checkExpanded = () => {
            const allExpanded = treeViewRef.current?.isAllExpanded() ?? true
            if ((allExpanded && isAllExpanded !== true) || (!allExpanded && isAllExpanded === true)) {
                navigate({
                    search: (prev) => ({
                        ...prev,
                        treeExpanded: allExpanded ? undefined : 'false',
                    }),
                    replace: true,
                })
            }
        }
        // Check initially and periodically to sync with URL
        checkExpanded()
        const interval = setInterval(checkExpanded, 100)
        return () => clearInterval(interval)
    }, [trace.traceId, isAllExpanded, navigate])

    // Collapse left panel when timeline is shown
    useEffect(() => {
        if ((showTimeline || showWaterfall) && panelRef.current) {
            panelRef.current.collapse()
        }
    }, [showTimeline, showWaterfall])

    return (
        <TooltipProvider>
            <ResizablePanelGroup
                key={layoutVersion}
                direction="horizontal"
                className="flex-1 flex-col h-full"
            >
                <ResizablePanel
                    ref={panelRef}
                    className="max-w-1/3 min-w-[20px] transition-[flex-basis,flex-grow] duration-300 ease-in-out data-[transitioning=false]:duration-0"
                    defaultSize={33}
                    collapsible={true}
                    minSize={1}
                    data-transitioning="true"
                >
                    <div ref={panelElementRef} className='w-full h-full'>
                        <div ref={leftPanelRef} className='w-full h-full'>
                            <AnimatePresence mode="wait">
                                {isCollapsed ? (
                                    <motion.div
                                        key="collapsed"
                                        initial={{ opacity: 0 }}
                                        animate={{ opacity: 1 }}
                                        exit={{ opacity: 0 }}
                                        transition={{ duration: 0.3, ease: "easeInOut" }}
                                        onClick={() => {
                                            navigate({
                                                search: (prev) => ({
                                                    ...prev,
                                                    panelCollapsed: undefined,
                                                }),
                                                replace: true,
                                            })
                                            setLayoutVersion((v) => v + 1)
                                        }}
                                        className='w-full h-full flex items-center justify-center cursor-pointer rounded-sm p-1 hover:bg-brand-main-500/50'
                                    >
                                        <motion.div
                                            className='flex flex-col items-center justify-center gap-2 text-white/60'
                                            whileHover={{ scale: 1.1 }}
                                            transition={{ duration: 0.1 }}
                                        >
                                            <ChevronRight className='w-4 h-4' />
                                        </motion.div>
                                    </motion.div>
                                ) : (
                                    <motion.div
                                        key="expanded"
                                        initial={{ opacity: 0, x: -20 }}
                                        animate={{ opacity: 1, x: 0 }}
                                        exit={{ opacity: 0, x: -20 }}
                                        transition={{ duration: 0.1, ease: "easeInOut" }}
                                        className='w-full h-full'
                                    >
                                        <div className='flex items-center justify-start gap-2 w-full pt-2 px-1.5'>
                                            <InputWithIcon icon={<Search className='w-4 h-4' />} placeholder='Search' className='border' />
                                            <div className='flex items-center justify-center gap-0.5'>
                                                {isAllExpanded ? (
                                                    <Tooltip content="Collapse All">
                                                        <Button
                                                            onClick={() => {
                                                                treeViewRef.current?.collapseAll()
                                                                navigate({
                                                                    search: (prev) => ({
                                                                        ...prev,
                                                                        treeExpanded: 'false',
                                                                    }),
                                                                    replace: true,
                                                                })
                                                            }}
                                                            variant='ghost'
                                                            size='icon'
                                                            title="Collapse All"
                                                        >
                                                            <Iconify.Icon icon='bi:arrows-collapse' className='w-5 h-5 text-white/60' />
                                                        </Button>
                                                    </Tooltip>
                                                ) : (
                                                    <Tooltip content="Expand All">
                                                        <Button
                                                            onClick={() => {
                                                                treeViewRef.current?.expandAll()
                                                                navigate({
                                                                    search: (prev) => ({
                                                                        ...prev,
                                                                        treeExpanded: undefined,
                                                                    }),
                                                                    replace: true,
                                                                })
                                                            }}
                                                            variant='ghost'
                                                            size='icon'
                                                            title="Expand All"
                                                        >
                                                            <Iconify.Icon icon='bi:arrows-expand' className='w-5 h-5 text-white/60' />
                                                        </Button>
                                                    </Tooltip>
                                                )}
                                                <Tooltip content={showTimeline ? "Hide Timeline" : "Show Timeline"}>
                                                    <Button
                                                        variant='ghost'
                                                        size='icon'
                                                        onClick={() => {
                                                            navigate({
                                                                search: (prev) => ({
                                                                    ...prev,
                                                                    view: showTimeline ? undefined : 'timeline',
                                                                    timeline: undefined,
                                                                }),
                                                                replace: true,
                                                            })
                                                        }}
                                                    >
                                                        <Iconify.Icon
                                                            icon='ic:round-view-timeline'
                                                            className={cn('w-6 h-6 transition-colors', showTimeline ? 'text-brand-secondary-400' : 'text-white/60')}
                                                        />
                                                    </Button>
                                                </Tooltip>
                                                <Tooltip content={showWaterfall ? "Hide Waterfall" : "Show Waterfall"}>
                                                    <Button
                                                        variant='ghost'
                                                        size='icon'
                                                        onClick={() => {
                                                            navigate({
                                                                search: (prev) => ({
                                                                    ...prev,
                                                                    view: showWaterfall ? undefined : 'waterfall',
                                                                    timeline: undefined,
                                                                }),
                                                                replace: true,
                                                            })
                                                        }}
                                                    >
                                                        <Iconify.Icon
                                                            icon='material-symbols:waterfall-chart-rounded'
                                                            className={cn('w-6 h-6 transition-colors', showWaterfall ? 'text-brand-secondary-400' : 'text-white/60')}
                                                        />
                                                    </Button>
                                                </Tooltip>
                                                <Popover>
                                                    <Tooltip content="Options">
                                                        <PopoverTrigger asChild>
                                                            <Button variant='ghost' size='icon'>
                                                                <Iconify.Icon icon='mynaui:cog-two' className='w-6 h-6 text-white/60' />
                                                            </Button>
                                                        </PopoverTrigger>
                                                    </Tooltip>
                                                    <PopoverContent side='bottom' align='end' className='p-1 w-auto'>
                                                        <div className='flex items-start justify-start gap-2 border-b border-brand-main-600 p-2'>
                                                            <span className='text-xs font-semibold'>
                                                                Trace Options
                                                            </span>
                                                        </div>
                                                        <div className='flex flex-col items-start justify-start w-full'>
                                                            <div className='flex items-center justify-between gap-2 p-2'>
                                                                <Label htmlFor="show-trace-metadata" className='text-xs'>Show Trace Metadata</Label>
                                                                <Switch id="show-trace-metadata" checked={showMetadata} onCheckedChange={setShowMetadata} />
                                                            </div>

                                                            <div className='flex items-center justify-between gap-2 w-full p-2' id="show-status-badge">
                                                                <Label htmlFor="show-duration" className='text-xs'>Show Duration</Label>
                                                                <Switch id="show-duration" checked={showDuration} onCheckedChange={setShowDuration} />
                                                            </div>
                                                        </div>
                                                    </PopoverContent>
                                                </Popover>
                                            </div>
                                        </div>
                                        <div className='h-full overflow-auto px-1.5'>
                                            <TraceTreeView ref={treeViewRef} traceId={trace.traceId} hoveredSpanId={hoveredSpanId} />
                                        </div>
                                    </motion.div>
                                )}
                            </AnimatePresence>
                        </div>
                    </div>
                </ResizablePanel>
                <ResizableHandle
                    onDragging={(isDragging) => {
                        if (panelElementRef.current) {
                            panelElementRef.current.setAttribute('data-transitioning', String(!isDragging))
                        }
                    }}
                />
                <ResizablePanel className='min-w-2/3 space-y-4 py-2'>
                    <div className='h-full overflow-auto'>
                        {showTimeline && (
                            <div className='px-2 overflow-auto'>
                                <TraceTimeline traceId={trace.traceId} onSpanHover={setHoveredSpanId} selectedSpanId={selectedSpanId} />
                            </div>
                        )}
                        {showWaterfall && (
                            <div className='px-2 h-1/2 min-h-[280px] border-b border-brand-main-700 mb-2'>
                                <TraceWaterfall
                                    traceId={trace.traceId}
                                    selectedSpanId={selectedSpanId}
                                    onSelectSpan={(spanId) => {
                                        navigate({
                                            search: (prev) => ({ ...prev, span: spanId }),
                                            replace: true,
                                        })
                                    }}
                                />
                            </div>
                        )}
                        <TraceOverview trace={trace} selectedSpan={selectedSpan} allSpans={spans} />
                    </div>
                </ResizablePanel>
            </ResizablePanelGroup>
        </TooltipProvider >
    )
}


