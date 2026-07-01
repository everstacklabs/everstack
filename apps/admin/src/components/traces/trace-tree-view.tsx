import { useQuery } from '@tanstack/react-query'
import { useVirtualizer } from '@tanstack/react-virtual'
import { getTraceTree } from '@/server/traces'
import type { Span, SpanTreeNode } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { ui, Iconify } from '@everstack/ui'
import { Route } from '@/routes/observability/traces'
import { ChevronDown, ChevronRight, Loader2 } from 'lucide-react'
import { useState, useRef, useEffect, useCallback, useImperativeHandle, forwardRef, useMemo } from 'react'
import { flattenSpanTree, countSpanNodes } from '@/utils/trace-tree-flatten'
import { cn } from '@everstack/utils/functions/cn'
import { useTracesStore } from '@/stores/traces-store'
import { formatDuration, formatCost, calculatePercentage } from '@/utils/trace-formatters'
import { getSpanDisplayConfig } from '@/utils/span-title-name-map'
import { categoryIcons, categoryColors, categoryLabels, categoryChipSolid } from '@/utils/span-display-helpers'
import { getProviderAsset } from '@/components/providers/provider-icon'
import { getSpanCostUSD } from '@/utils/span-metrics'
import { costBadgeCls, statusBadge, statusTint } from './trace-viz'
import { DollarSign } from 'lucide-react'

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

// Tree layout constants
const INDENT_PER_LEVEL = 24  // pixels per depth level
const CONNECTOR_OFFSET = 12  // horizontal offset from left edge to vertical line center
const ROW_HEIGHT = 36        // base row height without metadata
const ROW_HEIGHT_WITH_META = 56  // row height with metadata

// Above this many spans, the recursive renderer janks; switch to a virtualized
// flat list (performance mode: depth indentation instead of connector lines).
const VIRTUALIZE_THRESHOLD = 200
const VIRTUAL_ROW_HEIGHT = 40

import type { SpanDisplayConfig } from '@/utils/traces-common'

// Render the span's category chip. Provider (model) spans show the real
// provider/model brand logo (Claude, Cohere, ...) on a neutral chip; every other
// category gets a full-colour chip with a dark on-hue glyph.
function getCategoryIcon(displayConfig: SpanDisplayConfig) {
    const { category } = displayConfig
    const baseClasses = "w-5 h-5 rounded flex items-center justify-center flex-shrink-0"

    if (category === 'provider' && displayConfig.provider) {
        const asset = getProviderAsset(displayConfig.provider)
        if (asset.type === 'image') {
            return (
                <div className={cn(baseClasses, "bg-white/10 border border-white/10")}>
                    <img
                        src={asset.value}
                        alt=""
                        className={cn("w-3.5 h-3.5 object-contain", asset.light && "brightness-0 invert")}
                    />
                </div>
            )
        }
    }

    const chip = categoryChipSolid[category]
    return (
        <div className={cn(baseClasses, chip.bg, "border", chip.border)}>
            <Iconify.Icon icon={categoryIcons[category]} className={cn("w-3.5 h-3.5", chip.icon)} />
        </div>
    )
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

    // Get display configuration for this span
    const displayConfig = useMemo(() => getSpanDisplayConfig(span), [span])
    const colors = categoryColors[displayConfig.category]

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
                                {getCategoryIcon(displayConfig)}
                                <span className="truncate text-xs">{displayConfig.title}</span>
                                {displayConfig.subtitle && (
                                    <span className="text-xs text-white/50 truncate">{displayConfig.subtitle}</span>
                                )}
                            </div>
                            <div className="flex items-center gap-2 flex-shrink-0">
                                {/* Cost badge (P0.4) */}
                                {(() => {
                                    const costTotal = getSpanCostUSD(span)
                                    if (costTotal <= 0) return null
                                    return (
                                        <Badge className={cn('text-[10px] px-1.5 py-0 h-4 font-normal border gap-0.5', costBadgeCls)}>
                                            <DollarSign className="h-2.5 w-2.5" />
                                            {formatCost(costTotal)}
                                        </Badge>
                                    )
                                })()}
                                {/* Category badge */}
                                <Badge className={cn("text-[10px] px-1.5 py-0 h-4 font-normal", colors.bg, colors.text, "border", colors.border)}>
                                    {categoryLabels[displayConfig.category]}
                                </Badge>
                                {showDuration && (
                                    <div className="flex items-center gap-2 text-xs text-white/50 font-mono">
                                        <span>{formatDuration(span.duration)}</span>
                                        <span className="text-white/30">({calculatePercentage(span.duration, totalDuration)})</span>
                                    </div>
                                )}
                            </div>
                        </div>
                        {showMetadata && <div className="flex items-start justify-start gap-2">
                            {nodeName && (
                                <Badge className={cn('text-[10px] px-1.5 py-0 h-4 font-normal border', statusBadge('neutral'))}>
                                    {nodeName}
                                </Badge>
                            )}
                            {observationType && (
                                <Badge className={cn('text-[10px] px-1.5 py-0 h-4 font-normal border', statusBadge('neutral'))}>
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

/**
 * A single flat span row for the virtualized (performance-mode) renderer. No
 * connector lines: depth is shown by indentation so each row is independent and
 * can be windowed. Keeps the same icon/title/badges and click-to-select.
 */
function FlatSpanRow({
    span,
    depth,
    hasChildren,
    expanded,
    selected,
    hovered,
    onToggle,
}: {
    span: Span
    depth: number
    hasChildren: boolean
    expanded: boolean
    selected: boolean
    hovered: boolean
    onToggle: () => void
}) {
    const navigate = Route.useNavigate()
    const displayConfig = getSpanDisplayConfig(span)
    const statusBadgeVariant =
        span.statusCode?.toUpperCase() === 'ERROR'
            ? 'error'
            : span.statusCode?.toUpperCase() === 'OK'
                ? 'success'
                : 'default'

    return (
        <div
            className={cn(
                'flex w-full items-center gap-2 rounded border border-transparent px-2 py-1.5 text-sm transition-colors cursor-pointer',
                selected
                    ? 'bg-brand-secondary-500/10 border-brand-main-600/30'
                    : hovered
                        ? 'bg-brand-secondary-500/20 border-brand-secondary-500/50'
                        : 'hover:bg-brand-secondary-500/10 hover:border-brand-main-600/30',
            )}
            style={{ paddingLeft: `${depth * INDENT_PER_LEVEL + 6}px`, height: VIRTUAL_ROW_HEIGHT }}
            onClick={() => navigate({ search: (prev) => ({ ...prev, span: span.spanId || undefined }) })}
        >
            {hasChildren ? (
                <button
                    type="button"
                    className="flex-shrink-0 rounded bg-brand-main-450 p-0.5"
                    onClick={(e) => {
                        e.stopPropagation()
                        onToggle()
                    }}
                >
                    {expanded ? (
                        <ChevronDown className="h-3.5 w-3.5 text-white/40" />
                    ) : (
                        <ChevronRight className="h-3.5 w-3.5 text-white/40" />
                    )}
                </button>
            ) : (
                <div className="w-4 flex-shrink-0" />
            )}
            {getCategoryIcon(displayConfig)}
            <span className="truncate text-white/90 text-xs">{displayConfig.title}</span>
            {displayConfig.subtitle && (
                <span className="truncate text-xs text-white/50">{displayConfig.subtitle}</span>
            )}
            <div className="ml-auto flex flex-shrink-0 items-center gap-2">
                <span className="font-mono text-[10px] text-white/40">{formatDuration(span.duration)}</span>
                <Badge variant={statusBadgeVariant} className="h-4 px-1.5 py-0 text-[10px] font-normal">
                    {span.statusCode}
                </Badge>
            </div>
        </div>
    )
}

/** Virtualized flat-list renderer for very large traces. */
function VirtualizedSpanTree({
    root,
    expandedMap,
    onExpandedChange,
    hoveredSpanId,
    totalNodes,
}: {
    root: SpanTreeNode
    expandedMap: Map<string, boolean>
    onExpandedChange: (spanId: string, expanded: boolean) => void
    hoveredSpanId?: string
    totalNodes: number
}) {
    const search = Route.useSearch()
    const selectedSpanId = search.span as string | undefined
    const scrollRef = useRef<HTMLDivElement>(null)

    const rows = useMemo(() => flattenSpanTree(root, expandedMap), [root, expandedMap])
    const virtualizer = useVirtualizer({
        count: rows.length,
        getScrollElement: () => scrollRef.current,
        estimateSize: () => VIRTUAL_ROW_HEIGHT,
        overscan: 12,
    })

    return (
        <div className="flex h-full flex-col">
            <div className="flex items-center gap-2 px-2 py-1 text-[11px] text-white/40">
                <span className="rounded border border-brand-main-600 bg-brand-main-800/50 px-1.5 py-0.5">
                    Performance mode
                </span>
                {totalNodes.toLocaleString()} spans, windowed for speed
            </div>
            <div ref={scrollRef} className="min-h-0 flex-1 overflow-auto">
                <div style={{ height: `${virtualizer.getTotalSize()}px`, position: 'relative', width: '100%' }}>
                    {virtualizer.getVirtualItems().map((vi) => {
                        const row = rows[vi.index]
                        return (
                            <div
                                key={row.spanId}
                                style={{
                                    position: 'absolute',
                                    top: 0,
                                    left: 0,
                                    width: '100%',
                                    transform: `translateY(${vi.start}px)`,
                                }}
                            >
                                <FlatSpanRow
                                    span={row.span as Span}
                                    depth={row.depth}
                                    hasChildren={row.hasChildren}
                                    expanded={expandedMap.get(row.spanId) ?? true}
                                    selected={selectedSpanId === row.spanId}
                                    hovered={hoveredSpanId === row.spanId}
                                    onToggle={() =>
                                        onExpandedChange(row.spanId, !(expandedMap.get(row.spanId) ?? true))
                                    }
                                />
                            </div>
                        )
                    })}
                </div>
            </div>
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
                <div className={cn('flex items-center justify-center h-64', statusTint.error.text)}>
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
        const totalNodes = countSpanNodes(treeRoot)

        if (totalNodes > VIRTUALIZE_THRESHOLD) {
            return (
                <VirtualizedSpanTree
                    root={treeRoot}
                    expandedMap={expandedMap}
                    onExpandedChange={handleExpandedChange}
                    hoveredSpanId={hoveredSpanId}
                    totalNodes={totalNodes}
                />
            )
        }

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