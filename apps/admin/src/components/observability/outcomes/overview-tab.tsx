import { ArrowDownRight, ArrowUpRight } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import type { OutcomeSummary } from '@/hooks/observability/use-outcomes'
import { deltaBadge } from '../metrics/delta'
import { formatCount, formatPercent } from '../metrics/format'
import { DeltaPill } from '../metrics/time-chart'
import {
  Panel,
  StatTile,
  changeBadge,
  type OutcomesContext,
  type ValueState,
} from './outcome-ui'
import { ScoreChartCard } from './score-chart-card'
import {
  CATEGORY_LABELS,
  HEADLINES,
  MIN_SAMPLES,
  WIN_RATE_DEF,
  formatScore,
  headlineDef,
  headlineSample,
  movers,
  scoreChange,
  scoreInfo,
  toNumber,
  verdictShares,
  winRateSample,
  type ScoreChange,
  type ScoreRow,
  type VerdictShare,
} from './scores'

const MOVERS_INFO = `Scores that moved at least 2 percentage points (2% for scores that are not rates) against the previous period of the same length, in the direction that matters for that score. Scores with fewer than ${MIN_SAMPLES} runs on either side are left out.`

const VERDICT_INFO =
  'Verdicts recorded on fix attempts by evals, annotations or the API: win, fail, draw or no change, as a share of judged attempts. The change next to win is against the previous period.'

export function OverviewTab({
  ctx,
  summary,
  valueState,
  rows,
  onRetry,
}: {
  ctx: OutcomesContext
  summary: OutcomeSummary | undefined
  valueState: ValueState
  rows: ScoreRow[]
  onRetry: () => void
}) {
  const current = summary?.current.dashboard
  const previous = summary?.previous.dashboard
  const runs = toNumber(current?.totalEvaluations)
  const previousRuns = toNumber(previous?.totalEvaluations)
  const sessions = toNumber(current?.uniqueSessions)
  const previousSessions = toNumber(previous?.uniqueSessions)
  const win = winRateSample(summary?.current.verdictRates)
  const previousWin = winRateSample(summary?.previous.verdictRates)
  const winChange = scoreChange(WIN_RATE_DEF, win, previousWin)
  const { regressions, improvements } = movers(rows)

  return (
    <div className="grid grid-cols-1 gap-3 p-3 md:grid-cols-12">
      <div className="md:col-span-6">
        <StatTile
          label="Scored runs"
          info="Agent runs the autoscorer scored in this range. Every number on this page is computed from these runs."
          state={valueState}
          value={formatCount(runs)}
          badge={deltaBadge(runs, previousRuns, null)}
          onRetry={onRetry}
        />
      </div>
      <div className="md:col-span-6">
        <StatTile
          label="Sessions"
          info="Distinct sessions among the scored runs."
          state={valueState}
          value={formatCount(sessions)}
          badge={deltaBadge(sessions, previousSessions, null)}
          onRetry={onRetry}
        />
      </div>
      {HEADLINES.map((h) => {
        const def = headlineDef(h)
        const cur = headlineSample(current, h)
        const prev = headlineSample(previous, h)
        return (
          <div key={h.id} className="min-w-0 md:col-span-6 xl:col-span-4">
            <ScoreChartCard
              ctx={ctx}
              scoreName={h.score}
              aggregation={h.aggregation}
              def={def}
              value={cur.value}
              valueState={valueState}
              change={scoreChange(def, cur, prev)}
              info={scoreInfo(def, cur.samples)}
              onRetryValue={onRetry}
            />
          </div>
        )
      })}

      <div className="min-w-0 md:col-span-12 xl:col-span-8">
        <Panel title="What changed" info={MOVERS_INFO}>
          {valueState === 'loading' ? (
            <div className="h-40 animate-pulse rounded bg-brand-main-800/40" />
          ) : previousRuns === 0 ? (
            <div className="rounded border border-dashed border-white/10 px-3 py-4 text-xs text-white/40 light:border-black/10 light:text-black/40">
              The previous period has no scored runs, so there is nothing to compare against.
            </div>
          ) : (
            <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
              <MoverList
                title="Got worse"
                icon={<ArrowDownRight className="size-3.5 text-danger" />}
                rows={regressions}
                empty="Nothing got worse by 2 points or more against the previous period."
                onOpen={ctx.openScore}
              />
              <MoverList
                title="Got better"
                icon={<ArrowUpRight className="size-3.5 text-success" />}
                rows={improvements}
                empty="Nothing got better by 2 points or more against the previous period."
                onOpen={ctx.openScore}
              />
            </div>
          )}
        </Panel>
      </div>

      <div className="min-w-0 md:col-span-12 xl:col-span-4">
        <Panel
          title="Fix attempt verdicts"
          info={VERDICT_INFO}
          aside={
            win.samples > 0 ? (
              <span className="text-[10px] text-white/35 light:text-black/35">
                {formatCount(win.samples)} judged
              </span>
            ) : undefined
          }
        >
          {valueState === 'loading' ? (
            <div className="h-40 animate-pulse rounded bg-brand-main-800/40" />
          ) : (
            <VerdictMix shares={verdictShares(summary?.current.verdictRates)} winChange={winChange} />
          )}
        </Panel>
      </div>
    </div>
  )
}

function MoverList({
  title,
  icon,
  rows,
  empty,
  onOpen,
}: {
  title: string
  icon: React.ReactNode
  rows: ScoreRow[]
  empty: string
  onOpen: (name: string) => void
}) {
  return (
    <div className="min-w-0">
      <div className="mb-1.5 flex items-center gap-1.5 text-xs text-white/60 light:text-black/60">
        {icon}
        {title}
      </div>
      {rows.length === 0 ? (
        <div className="rounded border border-dashed border-white/10 px-3 py-4 text-xs text-white/40 light:border-black/10 light:text-black/40">
          {empty}
        </div>
      ) : (
        <div className="space-y-1.5">
          {rows.map((row) => (
            <button
              key={row.name}
              type="button"
              onClick={() => onOpen(row.name)}
              className="flex w-full items-center justify-between gap-3 rounded border border-white/5 bg-white/[0.025] px-2.5 py-2 text-left transition-colors hover:border-brand-secondary-500/40 hover:bg-white/[0.05] light:border-black/5 light:bg-black/[0.025] light:hover:bg-black/[0.04]"
            >
              <div className="min-w-0">
                <div className="truncate text-xs text-white/85 light:text-black/85">{row.def.label}</div>
                <div className="text-[10px] text-white/35 light:text-black/35">
                  {CATEGORY_LABELS[row.def.category]}
                </div>
              </div>
              <div className="flex shrink-0 items-center gap-2">
                <span className="font-mono text-[11px] text-white/50 light:text-black/50">
                  {formatScore(row.def, row.previousValue)} to {formatScore(row.def, row.value)}
                </span>
                <DeltaPill badge={changeBadge(row.change)} />
              </div>
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

const VERDICT_BAR_CLASS: Record<VerdictShare['key'], string> = {
  win: 'bg-success',
  fail: 'bg-danger',
  draw: 'bg-warning',
  no_change: 'bg-white/25 light:bg-black/20',
}

function VerdictMix({
  shares,
  winChange,
}: {
  shares: VerdictShare[] | null
  winChange: ScoreChange | null
}) {
  if (!shares) {
    return (
      <div className="flex h-40 items-center justify-center text-center text-xs text-white/40 light:text-black/40">
        No fix attempts were judged in this range.
      </div>
    )
  }
  return (
    <div className="space-y-3">
      <div className="flex h-2.5 w-full overflow-hidden rounded-full bg-white/5 light:bg-black/5">
        {shares.map((s) =>
          s.value > 0 ? (
            <div
              key={s.key}
              className={cn('h-full', VERDICT_BAR_CLASS[s.key])}
              style={{ width: `${s.value * 100}%` }}
            />
          ) : null,
        )}
      </div>
      <div className="grid grid-cols-2 gap-x-4 gap-y-2">
        {shares.map((s) => (
          <div key={s.key} className="flex items-center justify-between gap-2 text-xs">
            <span className="flex items-center gap-1.5 text-white/60 light:text-black/60">
              <span className={cn('inline-block size-2 rounded-full', VERDICT_BAR_CLASS[s.key])} />
              {s.label}
            </span>
            <span className="flex items-center gap-1.5">
              {s.key === 'win' && <DeltaPill badge={changeBadge(winChange)} />}
              <span className="font-mono text-white light:text-brand-main-50">{formatPercent(s.value)}</span>
            </span>
          </div>
        ))}
      </div>
    </div>
  )
}
