import { useMemo } from 'react'
import { createFileRoute, Link } from '@tanstack/react-router'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { GitCompare, Loader2, Flag, ArrowDown, ArrowUp } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { useCompareEvalRuns, useEvalRunItems } from '@/hooks/evaluations/use-evals'
import type { EvalRun } from '@/server/evals'
import { comparePaired, pairItemsByScorer, pairItemsByMetric, type PairedComparison } from '@/utils/eval-stats'

const { Card, CardContent, CardHeader, CardTitle, Badge } = ui

const compareSearchSchema = z.object({
    // Comma-separated run ids, e.g. ?runs=id1,id2,id3
    runs: z.string().optional(),
})

export const Route = createFileRoute('/evaluations/runs_/compare')({
    component: EvalRunsCompare,
    validateSearch: compareSearchSchema,
})

const ACCENTS = [
    'text-brand-secondary-300',
    'text-amber-300 light:text-amber-700',
    'text-emerald-300 light:text-emerald-600',
    'text-sky-300 light:text-sky-700',
]

type ScoreEntry = { avgScore?: number; minScore?: number; maxScore?: number; count?: number }

function num(v: unknown): number | undefined {
    return typeof v === 'number' && Number.isFinite(v) ? v : undefined
}

/** Pull `{ scores: [...] }` out of a run's score_summary struct into a map. */
function runScoreMap(run: EvalRun): Record<string, ScoreEntry> {
    const scores = (run as { scoreSummary?: { scores?: unknown } })?.scoreSummary?.scores
    if (!Array.isArray(scores)) return {}
    const out: Record<string, ScoreEntry> = {}
    for (const s of scores as Array<Record<string, unknown>>) {
        const name = typeof s.name === 'string' ? s.name : null
        if (!name) continue
        out[name] = {
            avgScore: num(s.avgScore),
            minScore: num(s.minScore),
            maxScore: num(s.maxScore),
            count: num(s.count),
        }
    }
    return out
}

function EvalRunsCompare() {
    const gate = useFeatureGate(FeatureKey.EVALUATIONS)
    const search = Route.useSearch()

    const runIds = (search.runs ?? '')
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean)

    if (gate.isBlocked) {
        return (
            <FeatureGateBanner
                featureName="Evaluation Runs"
                description="Run evaluations with scheduled runs, regression detection, and scoring."
                requiredTier="Pro"
                upgradeUrl={gate.upgradeUrl}
                isCE={gate.isCE}
            />
        )
    }

    return (
        <div className="flex flex-col h-full w-full overflow-hidden">
            {runIds.length < 2 ? (
                <EmptyState />
            ) : (
                <ComparePanels runIds={runIds} />
            )}
        </div>
    )
}

function EmptyState() {
    return (
        <div className="flex-1 flex flex-col items-center justify-center text-white/40 light:text-black/40 gap-2">
            <GitCompare className="size-8 opacity-30" />
            <div className="text-sm">Select at least two eval runs to compare</div>
            <Link
                to="/evaluations/runs"
                className="text-xs text-brand-secondary-300 hover:text-brand-secondary-200"
            >
                Back to eval runs
            </Link>
        </div>
    )
}

function ComparePanels({ runIds }: { runIds: string[] }) {
    const { data, isLoading } = useCompareEvalRuns(runIds)
    const runs = data?.evalRuns ?? []
    const twoRuns = runs.length === 2

    // Statistical significance (D1): fetch per-item scores for the two compared
    // runs, pair by dataset item, and bootstrap a 95% CI on each scorer's mean
    // delta so we never call a regression on noise. 2-run comparisons only.
    const itemsA = useEvalRunItems(runs[0]?.id ?? '', twoRuns, 1000)
    const itemsB = useEvalRunItems(runs[1]?.id ?? '', twoRuns, 1000)
    const significance = useMemo<Record<string, PairedComparison>>(() => {
        if (!twoRuns || !itemsA.data || !itemsB.data) return {}
        const paired = pairItemsByScorer(itemsA.data, itemsB.data)
        const out: Record<string, PairedComparison> = {}
        for (const [name, p] of Object.entries(paired)) out[name] = comparePaired(p.a, p.b)
        return out
    }, [twoRuns, itemsA.data, itemsB.data])

    // Cost-aware eval (D5): bootstrap a CI on the per-item cost/latency delta so
    // a quality win that quietly doubled cost is visible — lower is better here.
    const costLatency = useMemo(() => {
        if (!twoRuns || !itemsA.data || !itemsB.data) return null
        const cost = pairItemsByMetric(itemsA.data, itemsB.data, (i) => i.cost)
        const lat = pairItemsByMetric(itemsA.data, itemsB.data, (i) => Number(i.latencyMs))
        return { cost: comparePaired(cost.a, cost.b), latency: comparePaired(lat.a, lat.b) }
    }, [twoRuns, itemsA.data, itemsB.data])

    if (isLoading) {
        return (
            <div className="flex-1 flex items-center justify-center text-white/40 light:text-black/40 text-xs">
                <Loader2 className="size-4 animate-spin mr-2" /> Loading runs…
            </div>
        )
    }

    if (runs.length < 2) {
        return (
            <div className="flex-1 flex items-center justify-center text-white/40 light:text-black/40 text-xs">
                Could not load two or more of the selected runs.
            </div>
        )
    }

    return (
        <div className="flex-1 min-h-0 overflow-auto p-3 space-y-3">
            {twoRuns && <OverallVerdict significance={significance} costLatency={costLatency} />}
            <div
                className="grid gap-3"
                style={{ gridTemplateColumns: `repeat(${runs.length}, minmax(0, 1fr))` }}
            >
                {runs.map((run, i) => (
                    <RunCard key={run.id} run={run} accent={ACCENTS[i % ACCENTS.length]} />
                ))}
            </div>
            <ScoreMatrix runs={runs} significance={significance} />
            {costLatency && <CostLatencyMatrix cl={costLatency} />}
        </div>
    )
}

/**
 * One-line headline of the comparison: how many scorers significantly improved /
 * regressed (CI excludes zero) vs were inconclusive, plus the cost verdict. The
 * honest summary — a candidate "wins" only if it has significant gains and no
 * significant regressions.
 */
function OverallVerdict({
    significance,
    costLatency,
}: {
    significance: Record<string, PairedComparison>
    costLatency: { cost: PairedComparison; latency: PairedComparison } | null
}) {
    const verdicts = Object.values(significance)
    if (verdicts.length === 0) return null
    const improved = verdicts.filter((s) => s.verdict === 'improvement').length
    const regressed = verdicts.filter((s) => s.verdict === 'regression').length
    const inconclusive = verdicts.filter((s) => s.verdict === 'inconclusive' || s.verdict === 'insufficient').length
    const costUp = costLatency?.cost.verdict === 'improvement' || costLatency?.cost.verdict === 'regression'
        ? costLatency.cost.meanDiff > 0
        : null

    const headline =
        regressed > 0 ? 'Significant regression — do not ship'
        : improved > 0 ? 'Significant improvement'
        : 'No significant change'
    const tone =
        regressed > 0 ? 'border-rose-500/30 bg-rose-500/10 text-rose-300 light:text-rose-600'
        : improved > 0 ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-300 light:text-emerald-600'
        : 'border-amber-500/25 bg-amber-500/8 text-amber-300/90 light:text-amber-700/90'

    return (
        <div className={cn('rounded border px-3 py-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs', tone)}>
            <span className="font-medium">{headline}</span>
            <span className="text-white/55 light:text-black/55">
                {improved} improved · {regressed} regressed · {inconclusive} inconclusive
            </span>
            {costUp !== null && (
                <span className="text-white/55 light:text-black/55">
                    cost {costUp ? 'up' : 'down'} (significant)
                </span>
            )}
        </div>
    )
}

function RunCard({ run, accent }: { run: EvalRun; accent: string }) {
    const r = run as EvalRun & {
        status?: string
        totalItems?: number
        completedItems?: number
        failedItems?: number
        isBaseline?: boolean
        evalTargetType?: string
    }
    return (
        <Card className="border-brand-main-500 bg-brand-main-900/40">
            <CardHeader className="!pb-2 flex flex-row items-center justify-between gap-2">
                <CardTitle className={cn('text-sm truncate', accent)}>{run.name}</CardTitle>
                <div className="flex items-center gap-1 shrink-0">
                    {r.isBaseline && (
                        <Badge
                            variant="outline"
                            className="text-[10px] text-amber-400 light:text-amber-700 border-amber-500/30 inline-flex items-center gap-0.5"
                        >
                            <Flag className="h-2.5 w-2.5" /> Baseline
                        </Badge>
                    )}
                    <Badge variant="outline" className="text-[10px] text-white/60 light:text-black/60 border-brand-main-500">
                        {r.status ?? 'unknown'}
                    </Badge>
                </div>
            </CardHeader>
            <CardContent className="space-y-1.5 text-xs">
                <Row k="Target" v={r.evalTargetType || '—'} />
                <Row k="Total items" v={String(r.totalItems ?? 0)} />
                <Row k="Completed" v={String(r.completedItems ?? 0)} />
                <Row k="Failed" v={String(r.failedItems ?? 0)} />
            </CardContent>
        </Card>
    )
}

function Row({ k, v }: { k: string; v: string }) {
    return (
        <div className="flex items-center justify-between">
            <span className="text-white/40 light:text-black/40">{k}</span>
            <span className="text-white/90 light:text-black/90 font-mono">{v}</span>
        </div>
    )
}

function ScoreMatrix({ runs, significance }: { runs: EvalRun[]; significance: Record<string, PairedComparison> }) {
    const maps = runs.map(runScoreMap)
    const scorerNames = Array.from(new Set(maps.flatMap((m) => Object.keys(m)))).sort()

    if (scorerNames.length === 0) {
        return (
            <Card className="border-brand-main-500 bg-brand-main-900/40">
                <CardContent className="p-6 text-center text-white/30 light:text-black/30 text-xs">
                    None of these runs have scores yet.
                </CardContent>
            </Card>
        )
    }

    return (
        <Card className="border-brand-main-500 bg-brand-main-900/40">
            <CardHeader className="!pb-1.5">
                <CardTitle className="text-white light:text-brand-main-50 text-sm flex items-center gap-2">
                    <GitCompare className="h-3.5 w-3.5 text-brand-secondary-400" />
                    Score comparison
                    <span className="text-[10px] text-white/30 light:text-black/30 font-normal">
                        (best per row highlighted{runs.length === 2 ? ', Δ vs first run' : ''})
                    </span>
                </CardTitle>
            </CardHeader>
            <CardContent className="!pt-0 overflow-x-auto">
                <table className="w-full text-xs border-collapse">
                    <thead>
                        <tr className="text-white/40 light:text-black/40 border-b border-brand-main-700/60">
                            <th className="text-left font-normal py-1.5 pr-3">Scorer</th>
                            {runs.map((run, i) => (
                                <th
                                    key={run.id}
                                    className={cn('text-right font-normal py-1.5 px-3', ACCENTS[i % ACCENTS.length])}
                                >
                                    {run.name}
                                </th>
                            ))}
                            {runs.length === 2 && (
                                <th className="text-right font-normal py-1.5 pl-3">Δ (95% CI)</th>
                            )}
                        </tr>
                    </thead>
                    <tbody>
                        {scorerNames.map((name) => {
                            const values = maps.map((m) => m[name]?.avgScore)
                            const present = values.filter((v): v is number => v !== undefined)
                            const best = present.length ? Math.max(...present) : undefined
                            const delta =
                                runs.length === 2 &&
                                values[0] !== undefined &&
                                values[1] !== undefined
                                    ? values[1] - values[0]
                                    : undefined
                            return (
                                <tr key={name} className="border-b border-brand-main-700/30 last:border-0">
                                    <td className="py-1.5 pr-3 text-white/70 light:text-black/70">{name}</td>
                                    {values.map((v, i) => (
                                        <td
                                            key={i}
                                            className={cn(
                                                'py-1.5 px-3 text-right font-mono',
                                                v !== undefined && best !== undefined && v === best
                                                    ? 'text-emerald-300 light:text-emerald-600'
                                                    : 'text-white/80 light:text-black/80',
                                            )}
                                        >
                                            {v !== undefined ? v.toFixed(3) : '—'}
                                        </td>
                                    ))}
                                    {runs.length === 2 && (
                                        <td className="py-1.5 pl-3 text-right font-mono align-top">
                                            {significance[name] ? (
                                                <SignificanceCell s={significance[name]} />
                                            ) : (
                                                <DeltaCell delta={delta} />
                                            )}
                                        </td>
                                    )}
                                </tr>
                            )
                        })}
                    </tbody>
                </table>
            </CardContent>
        </Card>
    )
}

const VERDICT_STYLE: Record<PairedComparison['verdict'], { cls: string; label: string }> = {
    improvement: { cls: 'text-emerald-400 light:text-emerald-600', label: 'improvement' },
    regression: { cls: 'text-rose-400 light:text-rose-600', label: 'regression' },
    inconclusive: { cls: 'text-amber-400/80 light:text-amber-700/80', label: 'not significant' },
    insufficient: { cls: 'text-white/30 light:text-black/30', label: 'n too low' },
}

/**
 * Honest delta: the mean score change with a 95% bootstrap CI and a verdict that
 * only says improvement/regression when the CI excludes zero — unlike every
 * competitor, which colours any raw delta green/red and lets teams ship on noise.
 */
function SignificanceCell({ s }: { s: PairedComparison }) {
    const style = VERDICT_STYLE[s.verdict]
    const sign = s.meanDiff > 0 ? '+' : s.meanDiff < 0 ? '−' : ''
    return (
        <div className="inline-flex flex-col items-end leading-tight gap-0.5">
            <span className={cn('font-mono', style.cls)}>
                {sign}
                {Math.abs(s.meanDiff).toFixed(3)}
            </span>
            {s.verdict !== 'insufficient' && (
                <span className="text-[10px] text-white/40 light:text-black/40 font-mono">
                    [{s.ciLow.toFixed(2)}, {s.ciHigh.toFixed(2)}]
                </span>
            )}
            <span className={cn('text-[10px]', style.cls)}>
                {style.label} · n={s.n}
            </span>
        </div>
    )
}

function CostLatencyMatrix({ cl }: { cl: { cost: PairedComparison; latency: PairedComparison } }) {
    const rows: { label: string; s: PairedComparison; fmt: (n: number) => string }[] = [
        { label: 'Cost / item', s: cl.cost, fmt: (n) => `$${n.toFixed(5)}` },
        { label: 'Latency / item', s: cl.latency, fmt: (n) => `${Math.round(n)} ms` },
    ]
    return (
        <Card className="border-brand-main-500 bg-brand-main-900/40">
            <CardHeader className="!pb-1.5">
                <CardTitle className="text-white light:text-brand-main-50 text-sm flex items-center gap-2">
                    <GitCompare className="h-3.5 w-3.5 text-brand-secondary-400" />
                    Cost & latency
                    <span className="text-[10px] text-white/30 light:text-black/30 font-normal">(lower is better · 95% CI)</span>
                </CardTitle>
            </CardHeader>
            <CardContent className="!pt-0 overflow-x-auto">
                <table className="w-full text-xs border-collapse">
                    <thead>
                        <tr className="text-white/40 light:text-black/40 border-b border-brand-main-700/60">
                            <th className="text-left font-normal py-1.5 pr-3">Metric</th>
                            <th className="text-right font-normal py-1.5 px-3">Baseline</th>
                            <th className="text-right font-normal py-1.5 px-3">Candidate</th>
                            <th className="text-right font-normal py-1.5 pl-3">Δ (95% CI)</th>
                        </tr>
                    </thead>
                    <tbody>
                        {rows.map((row) => (
                            <tr key={row.label} className="border-b border-brand-main-700/30 last:border-0">
                                <td className="py-1.5 pr-3 text-white/70 light:text-black/70">{row.label}</td>
                                <td className="py-1.5 px-3 text-right font-mono text-white/80 light:text-black/80">{row.fmt(row.s.meanA)}</td>
                                <td className="py-1.5 px-3 text-right font-mono text-white/80 light:text-black/80">{row.fmt(row.s.meanB)}</td>
                                <td className="py-1.5 pl-3 text-right font-mono align-top">
                                    <MetricDeltaCell s={row.s} fmt={row.fmt} />
                                </td>
                            </tr>
                        ))}
                    </tbody>
                </table>
            </CardContent>
        </Card>
    )
}

/** Lower-is-better delta (cost/latency): CI<0 = cheaper/faster, CI>0 = worse. */
function MetricDeltaCell({ s, fmt }: { s: PairedComparison; fmt: (n: number) => string }) {
    if (s.verdict === 'insufficient') return <span className="text-white/30 light:text-black/30">n too low</span>
    const significant = s.verdict === 'improvement' || s.verdict === 'regression'
    const good = significant && s.meanDiff < 0
    const bad = significant && s.meanDiff > 0
    const cls = good ? 'text-emerald-400 light:text-emerald-600' : bad ? 'text-rose-400 light:text-rose-600' : 'text-amber-400/80 light:text-amber-700/80'
    const sign = s.meanDiff > 0 ? '+' : s.meanDiff < 0 ? '−' : ''
    const label = !significant ? 'no significant change' : good ? 'cheaper/faster' : 'more expensive/slower'
    return (
        <div className="inline-flex flex-col items-end leading-tight gap-0.5">
            <span className={cn('font-mono', cls)}>
                {sign}
                {fmt(Math.abs(s.meanDiff))}
            </span>
            <span className="text-[10px] text-white/40 light:text-black/40 font-mono">
                [{fmt(s.ciLow)}, {fmt(s.ciHigh)}]
            </span>
            <span className={cn('text-[10px]', cls)}>
                {label} · n={s.n}
            </span>
        </div>
    )
}

function DeltaCell({ delta }: { delta?: number }) {
    if (delta === undefined) return <span className="text-white/30 light:text-black/30">—</span>
    if (Math.abs(delta) < 1e-9) return <span className="text-white/40 light:text-black/40">0</span>
    const up = delta > 0
    return (
        <span className={cn('inline-flex items-center gap-1', up ? 'text-emerald-400 light:text-emerald-600' : 'text-rose-400 light:text-rose-600')}>
            {up ? <ArrowUp className="h-3 w-3" /> : <ArrowDown className="h-3 w-3" />}
            {up ? '+' : '−'}
            {Math.abs(delta).toFixed(3)}
        </span>
    )
}
