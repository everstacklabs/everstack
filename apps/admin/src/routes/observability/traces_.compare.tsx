import { createFileRoute } from '@tanstack/react-router'
import { useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { ArrowLeftRight, ArrowRight, ArrowLeft, GitCompare, SearchX, FileDiff } from 'lucide-react'
import { SkelLine } from '@everstack/ui/rows'
import { getTrace, getTraceByID, getTraceScores } from '@/server/traces'
import { formatDuration, formatTokens, safeBigIntToNumber } from '@/utils/trace-formatters'
import { costChange, formatTraceCost, formatTracePrice } from '@/utils/trace-price'
import { getAttr } from '@/utils/traces-common'
import { diffWords, diffStats, type DiffOp } from '@/lib/diff'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { DetailHeading, QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { SlidingTabsList, SlidingTabsTrigger } from '@everstack/ui/rows'
import { SettingsCard, SettingsRow } from '@/components/deployments/sandbox/settings-rows'
import { DetailSection, FigureStrip } from '@/components/observability/detail-parts'

const { Badge, Tabs } = ui

/** The diff panes: one mono block, scrolled past a screen of output. */
const DIFF_PANE =
    'max-h-[480px] overflow-auto whitespace-pre-wrap rounded-md bg-[var(--es-control-bg)] p-3 font-mono text-[11px] leading-relaxed shadow-[0_0_0_0.5px_var(--es-edge)]'

/** A trace id field in the toolbar row. */
const TRACE_ID_INPUT =
    'h-7 w-60 min-w-0 rounded-md bg-[var(--es-control-bg)] px-2 font-mono text-[12px] text-brand-main-50 shadow-[0_0_0_0.5px_var(--es-edge-strong)] outline-none placeholder:font-sans placeholder:text-brand-main-450 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] max-md:flex-1'

const compareSearchSchema = z.object({
    a: z.string().optional(),
    b: z.string().optional(),
})

// Not nested under the Traces list (which renders no outlet), so the page
// shows at /observability/traces/compare.
export const Route = createFileRoute('/observability/traces_/compare')({
    component: TraceCompare,
    validateSearch: compareSearchSchema,
})

function TraceCompare() {
    const search = Route.useSearch()
    const navigate = Route.useNavigate()

    const traceAId = search.a ?? ''
    const traceBId = search.b ?? ''

    return (
        <div className="flex flex-col h-full w-full overflow-hidden">
            <PageToolbar>
                <DetailHeading backTo="/observability/traces" backLabel="Traces" title="Compare" />
                <div className="ml-auto flex min-w-0 items-center gap-1 max-md:ml-0 max-md:w-full">
                    <input
                        type="text"
                        aria-label="Trace A id"
                        placeholder="Trace A id"
                        value={traceAId}
                        onChange={(e) => navigate({ search: (p) => ({ ...p, a: e.target.value || undefined }), replace: true })}
                        className={TRACE_ID_INPUT}
                    />
                    <QuietIconButton
                        label="Swap"
                        icon={<ArrowLeftRight className="size-3.5" />}
                        onClick={() =>
                            navigate({
                                search: () => ({ a: traceBId || undefined, b: traceAId || undefined }),
                                replace: true,
                            })
                        }
                    />
                    <input
                        type="text"
                        aria-label="Trace B id"
                        placeholder="Trace B id"
                        value={traceBId}
                        onChange={(e) => navigate({ search: (p) => ({ ...p, b: e.target.value || undefined }), replace: true })}
                        className={TRACE_ID_INPUT}
                    />
                </div>
            </PageToolbar>

            {(!traceAId || !traceBId) ? (
                <ListEmpty icon={GitCompare} title="Enter two trace IDs to compare">
                    See the output diff, the scores and the duration, cost and token deltas side by side.
                </ListEmpty>
            ) : (
                <ComparePanels traceAId={traceAId} traceBId={traceBId} />
            )}
        </div>
    )
}

function ComparePanels({ traceAId, traceBId }: { traceAId: string; traceBId: string }) {
    return (
        <div className="min-h-0 flex-1 overflow-y-auto">
            <div className="space-y-7 p-4 pb-10 md:p-6">
                <div className="grid gap-7 lg:grid-cols-2">
                    <TracePane label="A" traceId={traceAId} />
                    <TracePane label="B" traceId={traceBId} />
                </div>
                <DeltasBar traceAId={traceAId} traceBId={traceBId} />
                <OutputDiff traceAId={traceAId} traceBId={traceBId} />
            </div>
        </div>
    )
}

function useTraceBundle(traceId: string) {
    const trace = useQuery({
        queryKey: ['compare-trace', traceId],
        queryFn: () => getTrace(traceId),
        enabled: !!traceId,
    })
    const spans = useQuery({
        queryKey: ['compare-spans', traceId],
        queryFn: () => getTraceByID(traceId),
        enabled: !!traceId,
    })
    const scores = useQuery({
        queryKey: ['compare-scores', traceId],
        queryFn: () => getTraceScores(traceId),
        enabled: !!traceId,
    })
    return { trace: trace.data ?? null, spans: spans.data ?? [], scores: scores.data ?? [], isLoading: trace.isLoading || spans.isLoading }
}

function TracePane({ label, traceId }: { label: string; traceId: string }) {
    const { trace, spans, scores, isLoading } = useTraceBundle(traceId)
    const id = `trace-${label.toLowerCase()}`

    if (isLoading) {
        return (
            <SettingsCard id={id} title={`Trace ${label}`} headline={<SkelLine className="my-1.5 w-40" />}>
                {['Model', 'Provider', 'Spans', 'Duration', 'Cost'].map((k) => (
                    <SettingsRow key={k} label={k}>
                        <SkelLine className="w-20" />
                    </SettingsRow>
                ))}
            </SettingsCard>
        )
    }
    if (!trace) {
        return (
            <SettingsCard id={id} title={`Trace ${label}`}>
                <ListEmpty compact icon={SearchX} title="Trace not found">
                    Check the trace ID and try again.
                </ListEmpty>
            </SettingsCard>
        )
    }

    const rootSpan = spans.find((s) => !s.parentSpanId || !spans.find((p) => p.spanId === s.parentSpanId)) ?? spans[0]
    const model = rootSpan ? getAttr(rootSpan, 'llm.model') || trace.llmModel : trace.llmModel
    const provider = rootSpan ? getAttr(rootSpan, 'llm.provider') || trace.provider : trace.provider

    return (
        <SettingsCard
            id={id}
            title={`Trace ${label}`}
            headline={<span className="font-mono text-[14px]">{trace.traceId.slice(0, 12)}...</span>}
            sub={trace.status}
        >
            <Row k="Model" v={model || '-'} />
            <Row k="Provider" v={provider || '-'} />
            <Row k="Spans" v={String(trace.spanCount)} />
            <Row k="Duration" v={formatDuration(Number(trace.totalDuration))} />
            <Row k="Est. cost" v={formatTracePrice(trace)} />
            {trace.tokenBreakdown && <Row k="Tokens" v={formatTokens(Number(trace.tokenBreakdown.totalTokens))} />}
            {scores.length > 0 && (
                <SettingsRow label="Scores">
                    <div className="flex flex-wrap justify-end gap-1">
                        {scores.map((s) => (
                            <Badge key={s.id} variant="outline" className="text-[11px] text-brand-main-200">
                                {s.name}: {scoreDisplay(s)}
                            </Badge>
                        ))}
                    </div>
                </SettingsRow>
            )}
        </SettingsCard>
    )
}

function Row({ k, v }: { k: string; v: string }) {
    return (
        <SettingsRow label={k}>
            <span className="font-mono text-xs text-brand-main-100">{v}</span>
        </SettingsRow>
    )
}

function scoreDisplay(s: { dataType: string; numericValue?: number; stringValue?: string; booleanValue?: boolean }): string {
    if (s.dataType === 'NUMERIC' && s.numericValue !== undefined) return s.numericValue.toFixed(2)
    if (s.dataType === 'CATEGORICAL' && s.stringValue) return s.stringValue
    if (s.dataType === 'BOOLEAN' && s.booleanValue !== undefined) return s.booleanValue ? '✓' : '✗'
    return '-'
}

function DeltasBar({ traceAId, traceBId }: { traceAId: string; traceBId: string }) {
    const a = useTraceBundle(traceAId)
    const b = useTraceBundle(traceBId)
    if (!a.trace || !b.trace) return null

    const dDur = Number(b.trace.totalDuration) - Number(a.trace.totalDuration)
    const dCost = costChange(a.trace, b.trace)
    const dTokens =
        Number(b.trace.tokenBreakdown?.totalTokens ?? 0) - Number(a.trace.tokenBreakdown?.totalTokens ?? 0)

    return (
        <DetailSection id="compare-deltas" title="Deltas, B minus A" bare>
            <FigureStrip
                label="Deltas"
                className="grid-cols-3"
                figures={[
                    delta('Duration', formatDuration(Math.abs(dDur)), dDur),
                    dCost == null
                        ? { label: 'Est. cost', value: 'Unavailable' }
                        : delta('Est. cost', formatTraceCost(Math.abs(dCost)), dCost),
                    delta('Tokens', formatTokens(Math.abs(dTokens)), dTokens),
                ]}
            />
        </DetailSection>
    )
}

/** B costing more reads as a warning, B costing less as a gain. */
function delta(label: string, value: string, sign: number) {
    const arrow = sign === 0 ? null : sign > 0 ? <ArrowRight className="size-3.5" aria-hidden /> : <ArrowLeft className="size-3.5" aria-hidden />
    return {
        label,
        tone: sign === 0 ? undefined : sign > 0 ? ('warning' as const) : ('success' as const),
        value: (
            <span className="inline-flex items-center gap-1 font-mono">
                {arrow}
                {sign === 0 ? 'No change' : (sign > 0 ? '+' : '-') + value}
            </span>
        ),
    }
}

function OutputDiff({ traceAId, traceBId }: { traceAId: string; traceBId: string }) {
    const a = useTraceBundle(traceAId)
    const b = useTraceBundle(traceBId)
    const [side, setSide] = useState<'unified' | 'split'>('unified')

    const aOutput = useMemo(() => extractOutput(a.spans), [a.spans])
    const bOutput = useMemo(() => extractOutput(b.spans), [b.spans])

    const ops = useMemo(() => diffWords(aOutput, bOutput), [aOutput, bOutput])
    const stats = useMemo(() => diffStats(ops), [ops])

    return (
        <DetailSection
            id="compare-output"
            title="Output diff"
            meta={
                <span className="flex items-center gap-1.5 font-mono text-[11px] tabular-nums">
                    <span className="text-success">+{stats.adds}</span>
                    <span className="text-danger">-{stats.deletes}</span>
                </span>
            }
            action={
                <Tabs value={side} onValueChange={(v) => setSide(v as 'unified' | 'split')}>
                    <SlidingTabsList aria-label="Diff layout">
                        <SlidingTabsTrigger value="unified">Unified</SlidingTabsTrigger>
                        <SlidingTabsTrigger value="split">Split</SlidingTabsTrigger>
                    </SlidingTabsList>
                </Tabs>
            }
        >
            <div className="p-4">
                {!aOutput && !bOutput ? (
                    <ListEmpty compact icon={FileDiff} title="No output to compare">
                        Neither trace recorded an output.
                    </ListEmpty>
                ) : side === 'unified' ? (
                    <UnifiedDiff ops={ops} />
                ) : (
                    <SplitDiff aOutput={aOutput} bOutput={bOutput} ops={ops} />
                )}
            </div>
        </DetailSection>
    )
}

function UnifiedDiff({ ops }: { ops: DiffOp[] }) {
    return (
        <pre className={DIFF_PANE}>
            {ops.map((op, i) => (
                <span
                    key={i}
                    className={
                        op.type === 'insert'
                            ? 'rounded bg-success-surface-strong px-px text-success'
                            : op.type === 'delete'
                              ? 'rounded bg-danger-surface-strong px-px text-danger line-through'
                              : 'text-brand-main-200'
                    }
                >
                    {op.value}
                </span>
            ))}
        </pre>
    )
}

function SplitDiff({ aOutput, bOutput, ops }: { aOutput: string; bOutput: string; ops: DiffOp[] }) {
    return (
        <div className="grid grid-cols-2 gap-2">
            <pre className={DIFF_PANE}>
                {ops.map((op, i) =>
                    op.type === 'insert' ? null : (
                        <span
                            key={`a${i}`}
                            className={op.type === 'delete' ? 'rounded bg-danger-surface-strong px-px text-danger' : 'text-brand-main-200'}
                        >
                            {op.value}
                        </span>
                    ),
                )}
                {!aOutput && <span className="text-brand-main-400">(empty)</span>}
            </pre>
            <pre className={DIFF_PANE}>
                {ops.map((op, i) =>
                    op.type === 'delete' ? null : (
                        <span
                            key={`b${i}`}
                            className={op.type === 'insert' ? 'rounded bg-success-surface-strong px-px text-success' : 'text-brand-main-200'}
                        >
                            {op.value}
                        </span>
                    ),
                )}
                {!bOutput && <span className="text-brand-main-400">(empty)</span>}
            </pre>
        </div>
    )
}

function extractOutput(spans: Array<any>): string {
    if (!spans?.length) return ''
    // Find the root span: trace.output usually lives on it.
    const rootSpan =
        spans.find((s) => !s.parentSpanId || !spans.find((p) => p.spanId === s.parentSpanId)) ?? spans[0]
    if (!rootSpan) return ''
    const traceOutput = getAttr(rootSpan, 'trace.output')
    if (traceOutput) return traceOutput
    // Fall back to the response choices of the primary generation span.
    const gen = spans.find(
        (s) => s.spanName?.startsWith('provider.') || getAttr(s, 'observation.type') === 'GENERATION',
    )
    if (gen) {
        const choices = getAttr(gen, 'llm.response.choices')
        if (choices) return choices
        const output = getAttr(gen, 'trace.output') || getAttr(gen, 'output')
        if (output) return output
    }
    return ''
}

// safeBigIntToNumber is intentionally referenced to silence unused-import
// in dev TS configs; remove once we surface duration as a bigint anywhere.
export { safeBigIntToNumber as _unused_safeBigIntToNumber }
