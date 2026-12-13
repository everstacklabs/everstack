import { useState } from 'react'
import { Link } from '@tanstack/react-router'
import { RelativeTime } from '@everstack/admin-core'
import { cn } from '@everstack/utils/functions/cn'
import { SkelRows } from '@everstack/ui/rows'
import { ArrowUpRight, ChevronRight, Radio } from 'lucide-react'
import { usePermissions } from '@/hooks/auth'
import { useScoreEvidence } from '@/hooks/evaluations/use-evals'
import type { ScoreConfig } from '@/server/datasets'
import type { ScoreEvidence, ScoreFilter, ScoreSource } from '@/server/evals'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { ReviewAction } from './eval-item-sheet'
import { countLabel, scorerKind, scoreText } from './outcomes'
import { trafficScorer } from './traffic'
import { fieldHint } from './definition-fields'

const valueLabel = (row: ScoreEvidence) => {
  const value = row.value?.kind.value
  if (typeof value === 'boolean') return value ? 'Yes' : 'No'
  if (typeof value === 'number') return scoreText(value)
  return typeof value === 'string' ? value : 'Unavailable'
}

const summarise = (rows: ScoreEvidence[]) => {
  if (!rows.length) return 'No scores yet'
  const values = rows.map((row) => row.value?.kind.value)
  if (values.every((v) => typeof v === 'boolean'))
    return `${values.filter(Boolean).length} of ${values.length} yes`
  if (values.every((v) => typeof v === 'number'))
    return `Mean ${scoreText(values.reduce((sum, v) => sum + v, 0) / values.length)}`
  return `Latest · ${valueLabel(rows[0])}`
}

const labels = {
  run: 'Evaluation runs',
  traffic: 'Live traffic',
  review: 'Human review',
}

export function ScorerHistory({
  scorer,
  initialSource,
}: {
  scorer: ScoreConfig
  initialSource?: ScoreSource
}) {
  const { can } = usePermissions()
  const [source, setSource] = useState<ScoreSource>(
    initialSource ?? (scorerKind(scorer) === 'manual' ? 'review' : 'run'),
  )
  const run = useScoreEvidence({ source: 'run', scorerId: scorer.id })
  const traffic = useScoreEvidence({ source: 'traffic', scorerId: scorer.id })
  const review = useScoreEvidence({ source: 'review', scorerId: scorer.id })
  const history = { run, traffic, review }
  return (
    <div className="@container min-h-0 flex-1 overflow-y-auto text-[13px] text-brand-main-100 scrollbar-macos">
      <div className="grid grid-cols-1 divide-y divide-[var(--es-edge)] border-b border-[var(--es-edge)] @[620px]:grid-cols-3 @[620px]:divide-x @[620px]:divide-y-0">
        {(['run', 'traffic', 'review'] as const).map((key) => {
          const q = history[key]
          const rows = q.data?.pages[0].scores ?? []
          return (
            <button
              key={key}
              type="button"
              aria-pressed={key === source}
              onClick={() => setSource(key)}
              className={cn(
                'flex min-w-0 flex-col items-start gap-2 px-4 py-3 text-left hover:bg-[var(--es-hover)] focus-visible:outline-offset-[-3px]',
                source === key && 'bg-[var(--es-press)]',
              )}
            >
              <span className="flex w-full items-center justify-between gap-2 font-medium text-brand-main-50">
                {labels[key]}
                <ChevronRight className="size-3.5" />
              </span>
              <span className={cn(fieldHint, 'block w-full truncate')}>
                {q.isPending
                  ? 'Loading…'
                  : q.isError
                    ? 'Unavailable'
                    : summarise(rows)}
                {rows.length > 0
                  ? ` · Latest ${countLabel(rows.length, 'score')}`
                  : ''}
              </span>
              {rows.length > 0 && (
                <div
                  aria-hidden
                  className="flex h-5 w-full items-end gap-[3px]"
                >
                  {[...rows].reverse().map((row) => {
                    const v = row.value?.kind.value
                    const min = scorer.minValue ?? 0
                    const max = scorer.maxValue ?? 1
                    const n =
                      typeof v === 'number' && max > min
                        ? (v - min) / (max - min)
                        : typeof v === 'boolean'
                          ? Number(v)
                          : 0.55
                    return (
                      <span
                        key={row.id}
                        className={cn(
                          'w-2 max-w-3 flex-1 rounded-sm bg-brand-main-300',
                          v === false && 'bg-danger',
                        )}
                        style={{
                          height: `${Math.max(12, Math.min(100, n * 100))}%`,
                        }}
                      />
                    )
                  })}
                </div>
              )}
            </button>
          )
        })}
      </div>
      <div className="flex min-h-12 flex-wrap items-center justify-between gap-2 border-b border-[var(--es-edge)] px-4 py-2">
        <h2 className="font-medium text-brand-main-50">{labels[source]}</h2>
        {can('resource:create') &&
          source === 'traffic' &&
          trafficScorer(scorer) && (
            <Link
              to="/evaluations/online-evals"
              search={{ new: true, scorer: scorer.id }}
              className={QUIET_BUTTON}
            >
              <Radio />
              Use on live traffic
            </Link>
          )}
      </div>
      <EvidenceRows query={history[source]} source={source} />
    </div>
  )
}

export function TrafficHistory({ ruleId }: { ruleId: string }) {
  const query = useScoreEvidence({ source: 'traffic', ruleId })
  return <EvidenceRows query={query} source="traffic" rule />
}

function EvidenceRows({
  query,
  source,
  rule,
}: {
  query: ReturnType<typeof useScoreEvidence>
  source: ScoreFilter['source']
  rule?: boolean
}) {
  const { can } = usePermissions()
  const rows = query.data?.pages.flatMap((page) => page.scores) ?? []
  if (query.isPending)
    return <SkelRows label="Loading score history" count={4} bare />
  if (query.isError && !rows.length)
    return (
      <div className="flex flex-wrap items-center gap-2 px-4 py-6" role="alert">
        <p className={fieldHint}>
          Could not load these scores. {query.error.message}
        </p>
        <button
          type="button"
          className={QUIET_BUTTON}
          onClick={() => void query.refetch()}
        >
          Retry
        </button>
      </div>
    )
  if (!rows.length)
    return (
      <div className={cn(fieldHint, 'px-4 py-7')}>
        {source === 'run'
          ? 'Scores will appear after this scorer runs on a dataset.'
          : source === 'review'
            ? 'Submitted grades from queues you can access will appear here.'
            : 'Scores will appear when matching traces are graded.'}
      </div>
    )
  return (
    <div className="@container">
      <ul className="divide-y divide-[var(--es-edge)]">
        {rows.map((row) => {
          const style =
            'flex min-w-0 flex-1 items-center gap-2 py-2 text-brand-main-100 hover:text-brand-main-50 hover:underline'
          return (
            <li
              key={row.id}
              className="flex min-h-12 flex-wrap items-center gap-x-4 gap-y-1 px-4 py-1 text-[13px]"
            >
              <span
                className={cn(
                  'w-20 shrink-0 break-words font-medium tabular-nums text-brand-main-50',
                  row.value?.kind.value === false && 'text-danger',
                )}
              >
                {valueLabel(row)}
              </span>
              {source === 'run' ? (
                <Link
                  className={style}
                  to="/evaluations/runs/$runId"
                  params={{ runId: row.parentId }}
                  search={{ item: row.itemId }}
                >
                  <span className="truncate">
                    {row.parentName || 'Run'} · {row.itemId.slice(0, 8)}
                  </span>
                  <ArrowUpRight className="size-3 shrink-0" />
                </Link>
              ) : source === 'review' ? (
                <Link
                  className={style}
                  to="/evaluations/annotation-queues/$queueId/annotate"
                  params={{ queueId: row.parentId }}
                  search={{ item: row.itemId }}
                >
                  <span className="truncate">
                    {row.parentName} · {row.itemId.slice(0, 8)}
                  </span>
                  <ArrowUpRight className="size-3 shrink-0" />
                </Link>
              ) : (
                <Link
                  className={style}
                  to="/observability/traces"
                  search={{ trace: row.itemId }}
                >
                  <span className="truncate">
                    {row.source === 'api' ? 'API score' : 'Trace'} ·{' '}
                    {row.itemId.slice(0, 12)}
                  </span>
                  <ArrowUpRight className="size-3 shrink-0" />
                </Link>
              )}
              {rule ? (
                <Link
                  className="max-w-56 truncate text-brand-main-200 hover:underline"
                  to="/evaluations/score-configs/$configId"
                  params={{ configId: row.scorerId }}
                >
                  {row.scorerName}
                </Link>
              ) : source === 'traffic' && row.parentId ? (
                <Link
                  className={QUIET_BUTTON}
                  to="/evaluations/online-evals"
                  search={{ rule: row.parentId }}
                >
                  Live rule
                </Link>
              ) : (
                <span className={cn(fieldHint, 'max-w-52 truncate')}>
                  {row.scorerName}
                </span>
              )}
              <span
                className={cn(
                  fieldHint,
                  'w-24 tabular-nums @[600px]:text-right',
                )}
              >
                <RelativeTime value={row.recordedAt} />
              </span>
              {source === 'traffic' && can('resource:edit') && (
                <ReviewAction traceId={row.itemId} scorerId={row.scorerId} />
              )}
            </li>
          )
        })}
      </ul>
      {query.hasNextPage && (
        <div className="border-t border-[var(--es-edge)] px-4 py-3">
          <button
            type="button"
            className={QUIET_BUTTON}
            disabled={query.isFetchingNextPage}
            onClick={() => void query.fetchNextPage()}
          >
            {query.isFetchingNextPage
              ? 'Loading…'
              : query.isFetchNextPageError
                ? 'Retry loading scores'
                : 'Load older scores'}
          </button>
        </div>
      )}
    </div>
  )
}
