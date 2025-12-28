import { useQuery } from '@tanstack/react-query'
import { getTraceTree } from '@/server/traces'
import type { SpanTreeNode } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { ui } from '@everstack/ui'
import { Route } from '@/routes/observability/traces'
import { ChevronDown, ChevronRight, Loader2 } from 'lucide-react'
import { useState, useRef, useEffect, useCallback, useImperativeHandle, forwardRef } from 'react'
import { cn } from '@everstack/utils/functions/cn'
import { useTracesStore } from '@/stores/traces-store'

const { Badge, Collapsible, CollapsibleTrigger, CollapsibleContent } = ui

export interface TraceTreeViewRef {
    expandAll: () => void
    collapseAll: () => void
    isAllExpanded: () => boolean
}

interface TraceTreeViewProps {
    traceId: string
    hoveredSpanId?: string
}

// Format duration from nanoseconds
function formatDuration(duration: number | bigint): string {
    const num = typeof duration === 'bigint' ? Number(duration) : duration
    const ms = num / 1_000_000
    if (ms < 1000) return `${ms.toFixed(0)}ms`
    return `${(ms / 1000).toFixed(2)}s`
}

// Calculate percentage of total duration
function calculatePercentage(spanDuration: number | bigint, totalDuration: number | bigint): string {
    const spanMs = typeof spanDuration === 'bigint' ? Number(spanDuration) : spanDuration
    const totalMs = typeof totalDuration === 'bigint' ? Number(totalDuration) : totalDuration
    if (totalMs === 0) return '0%'
    return `${((spanMs / totalMs) * 100).toFixed(1)}%`
}

// Tree layout constants
const INDENT_PER_LEVEL = 24  // pixels per depth level
const CONNECTOR_OFFSET = 12  // horizontal offset from left edge to vertical line center
const ROW_HEIGHT = 36        // base row height without metadata
const ROW_HEIGHT_WITH_META = 56  // row height with metadata

// Get icon component for span kind
function getSpanKindIcon(spanKind: string) {
    const baseClasses = "w-4 h-4 rounded flex items-center justify-center flex-shrink-0"

    switch (spanKind) {
        case 'INTERNAL':
        case 'Internal':
            return (
                <div className={cn(baseClasses, "bg-blue-500/20 border border-blue-500/50")}>
                    <div className="w-1.5 h-1.5 rounded-full bg-blue-400" />
                </div>
            )
        case 'CLIENT':
        case 'Client':
            return (
                <div className={cn(baseClasses, "bg-purple-500/20 border border-purple-500/50")}>
                    <svg className="w-2 h-2 text-purple-400" fill="currentColor" viewBox="0 0 16 16">
                        <path d="M3 3h10v10H3z" />
                    </svg>
                </div>
            )
        case 'SERVER':
        case 'Server':
            return (
                <div className={cn(baseClasses, "bg-green-500/20 border border-green-500/50")}>
                    <svg className="w-2 h-2 text-green-400" fill="currentColor" viewBox="0 0 16 16">
                        <path d="M8 2l6 6-6 6-6-6z" />
                    </svg>
                </div>
            )
        case 'PRODUCER':
        case 'Producer':
            return (
                <div className={cn(baseClasses, "bg-orange-500/20 border border-orange-500/50")}>
                    <svg className="w-2 h-2 text-orange-400" fill="currentColor" viewBox="0 0 16 16">
                        <path d="M8 2l1.5 4L14 7.5l-4.5 1.5L8 13.5l-1.5-4L2 7.5l4.5-1.5z" />
                    </svg>
                </div>
            )
        case 'CONSUMER':
        case 'Consumer':
            return (
                <div className={cn(baseClasses, "bg-yellow-500/20 border border-yellow-500/50")}>
                    <svg className="w-2 h-2 text-yellow-400" fill="currentColor" viewBox="0 0 16 16">
                        <path d="M8 2l2 4h4l-3 3 1 4-4-2-4 2 1-4-3-3h4z" />
                    </svg>
                </div>
            )
        default:
            return (
                <div className={cn(baseClasses, "bg-gray-500/20 border border-gray-500/50")}>
                    <div className="w-1.5 h-1.5 rounded-full bg-gray-400" />
                </div>
            )
    }
}

interface SpanNodeProps {
    node: SpanTreeNode
    totalDuration: number | bigint
    depth: number
    isLast?: boolean
    expandedMap: Map<string, boolean>
    onExpandedChange: (spanId: string, expanded: boolean) => void
    hoveredSpanId?: string
}

function SpanNode({ node, totalDuration, depth, isLast = false, expandedMap, onExpandedChange, hoveredSpanId }: SpanNodeProps) {
    const navigate = Route.useNavigate()
    const search = Route.useSearch()
    const selectedSpanId = search.span as string | undefined
    const { showMetadata, showDuration } = useTracesStore()
    const hasChildren = node.children && node.children.length > 0
    const span = node.span

    if (!span) return null

    const spanId = span.spanId || ''
    const isExpanded = expandedMap.get(spanId) ?? true
    const handleExpandedChange = (expanded: boolean) => {
        onExpandedChange(spanId, expanded)
    }

    const statusBadgeVariant =
        span.statusCode?.toUpperCase() === 'ERROR'
            ? 'error'
            : span.statusCode?.toUpperCase() === 'OK'
                ? 'success'
                : 'default'

    const stepNumber = span.spanAttributes?.['span.step']
    const nodeName = span.spanAttributes?.['span.node']
    const observationType = span.spanAttributes?.['observation.type']

    // Calculate dynamic positions based on constants
    const lineLeft = (depth - 0.9) * INDENT_PER_LEVEL + CONNECTOR_OFFSET
    const horizontalLineWidth = INDENT_PER_LEVEL - CONNECTOR_OFFSET + 16 // extends to chevron area
    const verticalLineTop = showMetadata ? -ROW_HEIGHT_WITH_META + ROW_HEIGHT / 2 : -ROW_HEIGHT / 2
    const connectorTop = ROW_HEIGHT / 1.9  // center of the row

    return (
        <div className="relative w-full">
            {depth > 0 && (
                <>
                    {/* Vertical line from parent - extends from previous row to current connector point */}
                    <div
                        className="absolute border-l border-brand-main-400"
                        style={{
                            left: lineLeft,
                            top: verticalLineTop,
                            height: isLast
                                ? Math.abs(verticalLineTop) + connectorTop  // stop at connector for last child
                                : `calc(100% + ${Math.abs(verticalLineTop)}px)`, // continue through for non-last
                        }}
                    />

                    {/* Horizontal line to node - connects vertical line to chevron */}
                    <div
                        className="absolute border-t border-brand-main-400"
                        style={{
                            left: lineLeft,
                            top: connectorTop,
                            width: horizontalLineWidth,
                        }}
                    />
                </>
            )}

            <Collapsible open={isExpanded} onOpenChange={handleExpandedChange}>
                <div
                    className={cn(
                        'relative flex w-full border border-transparent items-start justify-start gap-2 py-2 px-2 rounded transition-colors group cursor-pointer',
                        selectedSpanId === span.spanId ? 'bg-brand-secondary-500/10 border-brand-main-600/30' :
                            hoveredSpanId === span.spanId ? 'bg-brand-secondary-500/20 border-brand-secondary-500/50 ring-1 ring-brand-secondary-500/30' :
                                'hover:bg-brand-secondary-500/10 hover:border-brand-main-600/30'
                    )}
                    style={{ paddingLeft: `${depth * INDENT_PER_LEVEL + 5}px` }}
                    onClick={() => {
                        navigate({
                            search: (prev) => ({
                                ...prev,
                                span: span?.spanId || undefined,
                            })
                        })
                    }}
                >
                    {hasChildren ? (
                        <CollapsibleTrigger asChild>
                            <div className="flex-shrink-0 mt-0.5 z-10" onClick={(e) => e.stopPropagation()}>
                                <div className="flex items-center justify-center p-0.5 rounded bg-brand-main-450">
                                    {isExpanded ? (
                                        <ChevronDown className="w-3.5 h-3.5 text-white/40 group-hover:text-white/60 transition" />
                                    ) : (
                                        <ChevronRight className="w-3.5 h-3.5 text-white/40 group-hover:text-white/60 transition" />
                                    )}
                                </div>
                            </div>
                        </CollapsibleTrigger>
                    ) : (
                        <div className="w-3.5 flex-shrink-0" />
                    )}

                    {/* Node content */}
                    <div className="flex-1 flex-col min-w-0 flex items-start justify-start gap-2 overflow-clip">
                        <div className="flex items-center gap-2 justify-between w-full text-sm text-white/90 truncate font-normal">
                            <div className="flex items-center gap-2">
                                {getSpanKindIcon(span.spanKind)}
                                {stepNumber && (
                                    <Badge className="text-[10px] px-1.5 py-0 h-4 bg-brand-main-600/30 text-brand-main-300 border-brand-main-500/30 font-normal">
                                        #{stepNumber}
                                    </Badge>
                                )}
                                {span.spanName}
                            </div>
                            {showDuration && <div className="flex items-center gap-2 flex-shrink-0 text-xs text-white/50 font-mono">
                                <span>{formatDuration(span.duration)}</span>
                                <span className="text-white/30">({calculatePercentage(span.duration, totalDuration)})</span>
                            </div>}
                        </div>
                        {showMetadata && <div className="flex items-start justify-start gap-2">
                            {nodeName && (
                                <Badge className="text-[10px] px-1.5 py-0 h-4 bg-purple-600/20 text-purple-300 border-purple-500/30 font-normal">
                                    {nodeName}
                                </Badge>
                            )}
                            {observationType && (
                                <Badge className="text-[10px] px-1.5 py-0 h-4 bg-blue-600/20 text-blue-300 border-blue-500/30 font-normal">
                                    {observationType}
                                </Badge>
                            )}
                            <Badge variant={statusBadgeVariant} className="text-[10px] px-1.5 py-0 h-4 font-normal">
                                {span.statusCode}
                            </Badge>
                        </div>}
                    </div>

                </div>

                {/* Children */}
                {hasChildren && isExpanded && (
                    <CollapsibleContent>
                        <div>
                            {node.children.map((child, idx) => (
                                <SpanNode
                                    key={child.span?.spanId || idx}
                                    node={child}
                                    totalDuration={totalDuration}
                                    depth={depth + 1}
                                    isLast={idx === node.children.length - 1}
                                    expandedMap={expandedMap}
                                    onExpandedChange={onExpandedChange}
                                    hoveredSpanId={hoveredSpanId}
                                />
                            ))}
                        </div>
                    </CollapsibleContent>
                )}
            </Collapsible>
        </div>
    )
}

export const TraceTreeView = forwardRef<TraceTreeViewRef, TraceTreeViewProps>(
    ({ traceId, hoveredSpanId }, ref) => {
        const { data: treeRoot, isLoading, error } = useQuery({
            queryKey: ['trace-tree', traceId],
            queryFn: () => getTraceTree(traceId),
            enabled: !!traceId,
        })

        // Track expanded state for all nodes by spanId
        const [expandedMap, setExpandedMap] = useState<Map<string, boolean>>(new Map())
        const treeRef = useRef<SpanTreeNode | null>(null)

        // Build a set of all span IDs in the tree
        const getAllSpanIds = useCallback((node: SpanTreeNode): string[] => {
            const ids: string[] = []
            if (node.span?.spanId) {
                ids.push(node.span.spanId)
            }
            if (node.children) {
                for (const child of node.children) {
                    ids.push(...getAllSpanIds(child))
                }
            }
            return ids
        }, [])

        // Get only span IDs of nodes that have children
        const getNodesWithChildren = useCallback((node: SpanTreeNode): string[] => {
            const ids: string[] = []
            if (node.children && node.children.length > 0 && node.span?.spanId) {
                ids.push(node.span.spanId)
            }
            if (node.children) {
                for (const child of node.children) {
                    ids.push(...getNodesWithChildren(child))
                }
            }
            return ids
        }, [])

        // Initialize all nodes as expanded by default
        useEffect(() => {
            if (treeRoot) {
                treeRef.current = treeRoot
                const allIds = getAllSpanIds(treeRoot)
                const newMap = new Map<string, boolean>()
                allIds.forEach(id => newMap.set(id, true))
                setExpandedMap(newMap)
            }
        }, [treeRoot, getAllSpanIds])

        // Expose expandAll and collapseAll via ref
        useImperativeHandle(ref, () => ({
            expandAll: () => {
                if (treeRef.current) {
                    const allIds = getAllSpanIds(treeRef.current)
                    const newMap = new Map<string, boolean>()
                    allIds.forEach(id => newMap.set(id, true))
                    setExpandedMap(newMap)
                }
            },
            collapseAll: () => {
                if (treeRef.current) {
                    const allIds = getAllSpanIds(treeRef.current)
                    const newMap = new Map<string, boolean>()
                    allIds.forEach(id => newMap.set(id, false))
                    setExpandedMap(newMap)
                }
            },
            isAllExpanded: () => {
                if (!treeRef.current) return true
                const nodesWithChildren = getNodesWithChildren(treeRef.current)
                if (nodesWithChildren.length === 0) return true
                // Check if all nodes with children are expanded
                return nodesWithChildren.every(id => expandedMap.get(id) === true)
            },
        }), [getAllSpanIds, getNodesWithChildren, expandedMap])

        const handleExpandedChange = useCallback((spanId: string, expanded: boolean) => {
            setExpandedMap(prev => {
                const next = new Map(prev)
                next.set(spanId, expanded)
                return next
            })
        }, [])

        if (isLoading) {
            return (
                <div className="flex items-center justify-center h-64">
                    <Loader2 className="size-6 animate-spin text-white/70" />
                </div>
            )
        }

        if (error) {
            return (
                <div className="flex items-center justify-center h-64 text-red-400">
                    Error loading trace tree: {error instanceof Error ? error.message : 'Unknown error'}
                </div>
            )
        }

        if (!treeRoot || !treeRoot.span) {
            return (
                <div className="flex items-center justify-center h-64 text-white/70">
                    No trace data found
                </div>
            )
        }

        // Get total duration from root span
        const totalDuration = treeRoot.span.duration

        return (
            <div className="py-2">
                <SpanNode
                    node={treeRoot}
                    totalDuration={totalDuration}
                    depth={0}
                    expandedMap={expandedMap}
                    onExpandedChange={handleExpandedChange}
                    hoveredSpanId={hoveredSpanId}
                />
            </div>
        )
    }
)