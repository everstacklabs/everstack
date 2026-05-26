import { useMemo, useState } from 'react'
import { recharts, ui } from '@everstacklabs/ui'
import type { Span } from '@everstacklabs/proto/everstack/traces/v1/traces_pb'
import { getAttr } from '@/utils/traces-common'
import { cn } from '@everstacklabs/utils/functions/cn'
import { DollarSign } from 'lucide-react'

const { Card, CardHeader, CardTitle, CardContent } = ui
const { Treemap, ResponsiveContainer, Tooltip } = recharts

/**
 * Cost rollup visualization for a single trace.
 *
 * Hierarchy: trace → node (or observation type when nodes are absent) → span.
 * Rendered as a Recharts Treemap because it's hierarchical, proportional,
 * clickable, and ships without adding a d3 dep. The plan called for a
 * sunburst — treemap solves the same job (attribute cost across nested
 * groups) and is more readable at the typical span counts (5-50 spans per
 * trace). Easy to swap to a sunburst later if we add d3.
 */

interface CostTreemapProps {
    spans: Span[]
    onSelectSpan?: (spanId: string) => void
}

type TreemapLeaf = {
    name: string
    size: number
    spanId: string
    fill: string
}

type TreemapGroup = {
    name: string
    children: TreemapLeaf[]
}

const PALETTE = [
    '#8b5cf6', '#06b6d4', '#3b82f6', '#10b981', '#f59e0b',
    '#a78bfa', '#7c3aed', '#c4b5fd', '#34d399', '#fb923c',
]

function spanCost(span: Span): number {
    const total = Number(getAttr(span, 'llm.cost.total') || 0)
    if (total > 0) return total
    // Fallback to estimated_usd attribute used by some emitters
    return Number(getAttr(span, 'cost.estimated_usd') || 0)
}

function groupKey(span: Span): string {
    // Prefer the workflow node attribute; fall back to observation type;
    // then to the span name's leading segment.
    return (
        getAttr(span, 'workflow.node') ||
        getAttr(span, 'node') ||
        getAttr(span, 'observation.type') ||
        span.spanName?.split('.')[0] ||
        'other'
    )
}

export function TraceCostTreemap({ spans, onSelectSpan }: CostTreemapProps) {
    const [hoveredGroup, setHoveredGroup] = useState<string | null>(null)

    const { tree, totalCost, costlySpan } = useMemo(() => {
        const groups = new Map<string, Span[]>()
        let total = 0
        let costly: { id: string; cost: number; name: string } | null = null

        for (const span of spans) {
            const cost = spanCost(span)
            if (cost <= 0) continue
            total += cost
            const key = groupKey(span)
            const arr = groups.get(key) ?? []
            arr.push(span)
            groups.set(key, arr)
            if (!costly || cost > costly.cost) {
                costly = { id: span.spanId, cost, name: span.spanName }
            }
        }

        const sortedGroups = Array.from(groups.entries()).sort(
            (a, b) => sumGroupCost(b[1]) - sumGroupCost(a[1])
        )

        const tree: TreemapGroup[] = sortedGroups.map(([name, groupSpans], gIdx) => ({
            name,
            children: groupSpans
                .map((span) => ({
                    name: shortenName(span.spanName),
                    size: spanCost(span),
                    spanId: span.spanId,
                    fill: PALETTE[gIdx % PALETTE.length],
                }))
                .sort((a, b) => b.size - a.size),
        }))

        return { tree, totalCost: total, costlySpan: costly }
    }, [spans])

    if (totalCost === 0) {
        return (
            <Card className="border-brand-main-500 bg-brand-main-900/50">
                <CardHeader className="!pb-2">
                    <CardTitle className="text-white text-sm flex items-center gap-1.5">
                        <DollarSign className="h-3.5 w-3.5 text-brand-main-200" />
                        Cost attribution
                    </CardTitle>
                </CardHeader>
                <CardContent className="!pt-0 flex items-center justify-center h-32 text-white/30 text-xs">
                    No cost data on this trace.
                </CardContent>
            </Card>
        )
    }

    return (
        <Card className="border-brand-main-500 bg-brand-main-900/50">
            <CardHeader className="!pb-2 flex flex-row items-center justify-between">
                <CardTitle className="text-white text-sm flex items-center gap-1.5">
                    <DollarSign className="h-3.5 w-3.5 text-brand-main-200" />
                    Cost attribution
                </CardTitle>
                <div className="text-xs text-white/40">
                    Total ${totalCost.toFixed(4)}
                    {costlySpan && (
                        <span className="ml-2 text-white/30">
                            top: <span className="text-amber-400">{shortenName(costlySpan.name)}</span>
                        </span>
                    )}
                </div>
            </CardHeader>
            <CardContent className="!pt-0 !pb-3">
                <ResponsiveContainer width="100%" height={260}>
                    <Treemap
                        data={tree}
                        dataKey="size"
                        nameKey="name"
                        stroke="#0f0f10"
                        content={
                            <CustomCell
                                hoveredGroup={hoveredGroup}
                                onSelectSpan={onSelectSpan}
                            />
                        }
                        onMouseEnter={(node: any) => {
                            if (node && node.depth === 1) setHoveredGroup(node.name)
                        }}
                        onMouseLeave={() => setHoveredGroup(null)}
                    >
                        <Tooltip content={<CostTooltip />} />
                    </Treemap>
                </ResponsiveContainer>

                {/* Legend / per-group totals */}
                <div className="flex flex-wrap gap-2 mt-2">
                    {tree.map((g, idx) => {
                        const gCost = g.children.reduce((sum, c) => sum + c.size, 0)
                        const pct = (gCost / totalCost) * 100
                        return (
                            <div
                                key={g.name}
                                className={cn(
                                    'flex items-center gap-1.5 text-[10px] px-1.5 py-0.5 rounded',
                                    'bg-brand-main-700/40 border border-brand-main-500'
                                )}
                                onMouseEnter={() => setHoveredGroup(g.name)}
                                onMouseLeave={() => setHoveredGroup(null)}
                            >
                                <span
                                    className="inline-block w-2 h-2 rounded-sm"
                                    style={{ backgroundColor: PALETTE[idx % PALETTE.length] }}
                                />
                                <span className="text-white/70">{g.name}</span>
                                <span className="text-white/30 font-mono">
                                    ${gCost.toFixed(4)} ({pct.toFixed(1)}%)
                                </span>
                            </div>
                        )
                    })}
                </div>
            </CardContent>
        </Card>
    )
}

function sumGroupCost(spans: Span[]): number {
    return spans.reduce((s, sp) => s + spanCost(sp), 0)
}

function shortenName(name: string): string {
    if (!name) return ''
    return name.length > 32 ? name.slice(0, 30) + '…' : name
}

function CustomCell(props: any) {
    const {
        depth, x, y, width, height, name, value, root, fill, spanId,
        hoveredGroup, onSelectSpan,
    } = props
    // Recharts passes parent group via `root` for leaf nodes (depth 2);
    // hide group rectangles (depth 1) when their parent is hovered we keep
    // them visible — but dim others.
    const isLeaf = depth === 2
    const parentName: string | undefined = isLeaf ? root?.name : undefined
    const dimmed = hoveredGroup && parentName && hoveredGroup !== parentName
    const cellFill = isLeaf ? fill ?? '#8b5cf6' : 'transparent'

    if (width <= 1 || height <= 1) return null

    return (
        <g
            onClick={() => {
                if (isLeaf && spanId && onSelectSpan) onSelectSpan(spanId)
            }}
            style={{ cursor: isLeaf && onSelectSpan ? 'pointer' : 'default' }}
            opacity={dimmed ? 0.25 : 1}
        >
            <rect
                x={x}
                y={y}
                width={width}
                height={height}
                fill={cellFill}
                stroke="#0f0f10"
                strokeWidth={isLeaf ? 1 : 0.5}
                rx={2}
            />
            {isLeaf && width > 50 && height > 18 && (
                <>
                    <text
                        x={x + 6}
                        y={y + 14}
                        fill="white"
                        fontSize={10}
                        fontFamily="ui-sans-serif, system-ui"
                        style={{ pointerEvents: 'none' }}
                    >
                        {shortenName(name)}
                    </text>
                    {height > 32 && (
                        <text
                            x={x + 6}
                            y={y + 26}
                            fill="rgba(255,255,255,0.7)"
                            fontSize={9}
                            fontFamily="ui-monospace, monospace"
                            style={{ pointerEvents: 'none' }}
                        >
                            ${typeof value === 'number' ? value.toFixed(4) : ''}
                        </text>
                    )}
                </>
            )}
        </g>
    )
}

function CostTooltip({ active, payload }: any) {
    if (!active || !payload?.length) return null
    const p = payload[0]
    const data = p?.payload
    if (!data || data.depth === 1) return null
    return (
        <div className="rounded border border-brand-main-500 bg-brand-main-800/95 backdrop-blur-sm p-2 shadow text-xs">
            <div className="text-white/80 font-medium mb-0.5">{data.name}</div>
            <div className="text-white/50 font-mono">
                ${typeof data.size === 'number' ? data.size.toFixed(6) : data.value?.toFixed(6) ?? '0'}
            </div>
            {data.root?.name && (
                <div className="text-white/30 text-[10px] mt-1">
                    group: {data.root.name}
                </div>
            )}
        </div>
    )
}
