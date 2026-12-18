import { useState, type ReactNode } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { ChevronDown, RotateCw } from 'lucide-react'
import { RelativeTime } from '@everstack/admin-core'
import { cn } from '@everstack/utils/functions/cn'
import { Button, toast } from '@everstack/ui/components'
import { usePermissions } from '@/hooks/auth'
import { useRetryEvalRun } from '@/hooks/evaluations/use-evals'
import type { ScoreConfig } from '@/server/datasets'
import type {
  DatasetMeasure,
  ReviewMeasure,
  TrafficMeasure,
} from '@/server/evals'
import { meanText, deltaText } from './comparison'
import {
  qualityComparison,
  datasetIssue,
  type LiveEvidence,
  type QualityRow,
} from './quality'
import { gradeKind } from './review'
import { countLabel, automatic } from './outcomes'
import { trafficScorer, liveOutcome } from './traffic'
import { SendForReview } from './send-for-review'

const muted = 'text-xs leading-[1.6] text-brand-main-300'
const link =
  'w-fit text-xs text-brand-main-100 underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50'
const body = 'min-w-0 space-y-1 px-4 py-2.5 leading-5 [overflow-wrap:anywhere]'
const section = 'flex min-w-0 flex-col divide-y divide-[var(--es-edge)]'
const missing = 'text-xs leading-5 text-brand-main-400'
const stat = 'flex min-w-0 flex-wrap items-baseline gap-x-2 tabular-nums'
const number = 'text-[15px] leading-5 text-brand-main-50'
const action = 'mt-0.5 h-7 px-2.5 text-xs'
const cellName =
  'px-4 pt-2 text-xs font-medium text-brand-main-300 @[810px]:hidden'

function RunLink({ m, children }: { m: DatasetMeasure; children: ReactNode }) {
  return (
    <Link
      className="hover:underline"
      to="/evaluations/runs/$runId"
      params={{ runId: m.runId }}
    >
      {children}
    </Link>
  )
}

function DatasetResult({
  m,
  scorer,
}: {
  m: DatasetMeasure
  scorer: ScoreConfig
}) {
  const { can } = usePermissions()
  const retry = useRetryEvalRun()
  const navigate = useNavigate()
  const issue = datasetIssue(m)
  const completed = m.status === 'completed'
  const compare = qualityComparison(m)
  const bool = gradeKind(scorer) === 'boolean'
  const delta =
    m.baselineMean !== undefined && m.pairedMean !== undefined
      ? m.pairedMean - m.baselineMean
      : undefined
  const label = m.runNumber ? `Run ${m.runNumber}` : m.runName || 'View run'
  const canRetry =
    can('resource:edit') &&
    !m.isBaseline &&
    (m.status === 'failed' || (completed && m.failed > 0))
  return (
    <div className={cn(body, issue && 'bg-danger-surface')}>
      <div className={stat}>
        <RunLink m={m}>
          <span className={cn(number, issue && 'text-danger')}>
            {issue === 'failed'
              ? 'No fresh result'
              : !completed
                ? m.status === 'running'
                  ? 'Running'
                  : m.status === 'pending'
                    ? 'Queued'
                    : 'Cancelled'
                : m.mean !== undefined
                  ? meanText(m.mean, bool)
                  : issue === 'incomplete'
                    ? 'Incomplete'
                    : countLabel(m.total, 'response')}
          </span>
        </RunLink>
        {compare && delta !== undefined && m.baselineMean !== undefined ? (
          <span className={cn(muted, issue === 'regression' && 'text-danger')}>
            {m.paired > 0 && m.paired !== m.total && m.pairedMean !== undefined
              ? `${meanText(m.baselineMean, bool)} → ${meanText(m.pairedMean, bool)} on ${countLabel(m.paired, 'pair')}`
              : delta === 0
                ? 'Unchanged'
                : `${deltaText(delta, bool)} from ${meanText(m.baselineMean, bool)}`}
          </span>
        ) : m.isBaseline ? (
          <span className={muted}>Baseline</span>
        ) : null}
      </div>
      {issue === 'failed' && (
        <p className="line-clamp-3 text-danger">
          {m.failureReason || 'The run failed before it could finish.'}
        </p>
      )}
      {issue === 'incomplete' && (
        <p className="text-danger">
          {m.failed
            ? `${m.failed} of ${m.total} responses failed`
            : `${m.scored} of ${m.total} responses scored`}
        </p>
      )}
      {issue === 'regression' && (
        <p className="text-danger">
          {m.paired > 0
            ? `${m.worse} of ${m.paired} answers got worse on ${m.datasetName}`
            : `Score fell on ${m.datasetName}`}
        </p>
      )}
      {m.minimum !== undefined &&
        completed &&
        m.mean !== undefined &&
        m.mean < m.minimum && (
          <p className="text-danger">
            Below the {meanText(m.minimum, bool)} minimum
          </p>
        )}
      <div className={muted}>
        <RunLink m={m}>
          {m.datasetName} · {label}
        </RunLink>
        {m.createdAt && (
          <>
            {' '}
            · <RelativeTime value={m.createdAt} />
          </>
        )}
      </div>
      {m.evaluationId && (
        <Link
          className={cn(muted, 'block truncate hover:underline')}
          to="/evaluations/$evaluationId"
          params={{ evaluationId: m.evaluationId }}
        >
          {m.runName || m.model}
        </Link>
      )}
      {canRetry ? (
        <Button
          variant="outline"
          size="sm"
          className={action}
          disabled={retry.isPending}
          onClick={() =>
            retry.mutate(
              { id: m.runId, retryAll: false },
              {
                onSuccess: () =>
                  void navigate({
                    to: '/evaluations/runs/$runId',
                    params: { runId: m.runId },
                  }),
                onError: (e) => toast.error(e.message),
              },
            )
          }
        >
          <RotateCw className="size-3" />
          {retry.isPending
            ? 'Starting…'
            : m.failed
              ? 'Retry failed rows'
              : 'Run again'}
        </Button>
      ) : compare ? (
        <Link
          className={cn(
            link,
            'inline-block',
            !!issue &&
              'inline-flex h-7 items-center rounded-md border border-[var(--es-edge-strong)] bg-background px-2.5 font-medium no-underline hover:bg-[var(--es-hover)]',
          )}
          to="/evaluations/runs/compare"
          search={compare}
        >
          {issue ? 'See why' : 'Compare with baseline'}
        </Link>
      ) : (
        !!issue && (
          <Link
            className={link}
            to="/evaluations/runs/$runId"
            params={{ runId: m.runId }}
          >
            Inspect run
          </Link>
        )
      )}
    </div>
  )
}

function Trend({ sample, bool }: { sample: TrafficMeasure; bool: boolean }) {
  const points = sample.days.flatMap((d) =>
    d.mean === undefined ? [] : [{ day: d.day, n: d.mean }],
  )
  if (points.length < 2) return null
  const min = Math.min(...points.map((p) => p.n)),
    max = Math.max(...points.map((p) => p.n))
  const start = Date.parse(points[0].day)
  const span = Date.parse(points[points.length - 1].day) - start
  if (!span) return null
  const label = points
    .map((p) => `${p.day} · ${meanText(p.n, bool)}`)
    .join(', ')
  return (
    <svg
      role="img"
      className="ml-auto h-5 w-24 self-center text-brand-main-200"
      viewBox="0 0 100 20"
    >
      <title>{label}</title>
      <polyline
        points={points
          .map(
            (p) =>
              `${2 + (96 * (Date.parse(p.day) - start)) / span},${max === min ? 10 : 16 - (12 * (p.n - min)) / (max - min)}`,
          )
          .join(' ')}
        stroke="currentColor"
        fill="none"
        strokeWidth="1.5"
        strokeLinejoin="round"
        strokeLinecap="round"
      />
    </svg>
  )
}

function LiveResult({
  result: v,
  scorer,
  days,
}: {
  result: LiveEvidence
  scorer: ScoreConfig
  days: number
}) {
  const { can } = usePermissions()
  const { rule: r, measure: m } = v
  const bool = gradeKind(scorer) === 'boolean'
  return (
    <div
      className={cn(
        body,
        v.failed ? 'bg-danger-surface' : v.flags > 0 && 'bg-warning-surface',
      )}
    >
      {v.failed && (
        <p className="line-clamp-3 text-danger">
          Live rule failed. {r?.lastRunError}
        </p>
      )}
      <div className={stat}>
        {v.flags > 0 ? (
          <>
            <span className={cn(number, 'text-warning')}>
              {v.flags.toLocaleString()} flagged
            </span>
            <span className="text-xs text-warning">
              of {v.scored.toLocaleString()}
            </span>
          </>
        ) : v.mean !== undefined ? (
          <span className={number}>{meanText(v.mean, bool)}</span>
        ) : v.scored > 0 ? (
          <span className={number}>{countLabel(v.scored, 'score')}</span>
        ) : (
          <span className={missing}>No scores in this period</span>
        )}
        {m && <Trend sample={m} bool={bool} />}
      </div>
      {v.scored > 0 && (
        <p className={muted}>
          {countLabel(v.scored, 'answer')} scored
          {m?.lastScoredAt && (
            <>
              {' '}
              · <RelativeTime value={m.lastScoredAt} />
            </>
          )}
        </p>
      )}
      {r ? (
        <Link
          to="/evaluations/online-evals"
          search={{ rule: r.id }}
          className={cn(muted, 'block truncate hover:underline')}
        >
          {r.name} · {liveOutcome(r).label}
        </Link>
      ) : (
        <span className={muted}>Past live rule</span>
      )}
      {v.flags > 0 && (
        <div className="flex flex-wrap items-center gap-3 pt-0.5">
          {can('resource:edit') && (
            <SendForReview
              selection={{ trafficRuleId: v.ruleId, scorerId: scorer.id, days }}
              outline
            >
              Review {v.flags.toLocaleString()}
            </SendForReview>
          )}
          {m?.latestFlaggedTraceId && (
            <Link
              className={link}
              to="/observability/traces"
              search={{ trace: m.latestFlaggedTraceId }}
            >
              Latest flagged trace
            </Link>
          )}
        </div>
      )}
    </div>
  )
}

function ReviewResult({ m }: { m: ReviewMeasure }) {
  const { can } = usePermissions()
  return (
    <div className={body}>
      {m.comparable ? (
        <div className={stat}>
          <span className={number}>
            {m.agreed} of {m.comparable}
          </span>
          <span className={muted}>
            {m.agreed === 1 ? 'agrees' : 'agree'} with the scorer
          </span>
        </div>
      ) : (
        <div className={stat}>
          <span className={number}>{m.reviewed || m.waiting}</span>
          <span className={muted}>
            {m.reviewed ? 'graded by hand' : 'waiting for review'}
          </span>
        </div>
      )}
      {m.comparable > 0 && m.agreed < m.comparable && (
        <p className={muted}>
          {countLabel(m.comparable - m.agreed, 'disagreement')}
        </p>
      )}
      <Link
        className={cn(muted, 'block truncate hover:underline')}
        to="/evaluations/annotation-queues/$queueId"
        params={{ queueId: m.queueId }}
      >
        {m.queueName}
      </Link>
      {m.waiting > 0 && (
        <div>
          {m.nextItemId && can('resource:edit') ? (
            <Link
              to="/evaluations/annotation-queues/$queueId/annotate"
              params={{ queueId: m.queueId }}
              search={{ item: m.nextItemId }}
              className={link}
            >
              Review {m.waiting.toLocaleString()}
            </Link>
          ) : (
            <span className={muted}>{m.waiting} remaining</span>
          )}
        </div>
      )}
    </div>
  )
}

type Status = 'loading' | 'unavailable' | 'ready'
export type EvidenceState = Record<'datasets' | 'live' | 'reviews', Status>

function Evidence<T>({
  heading,
  items,
  render,
  keyFor,
  alwaysShow,
  empty,
  state,
  noun,
}: {
  heading: string
  items: T[]
  render: (v: T) => ReactNode
  keyFor: (v: T) => string
  alwaysShow: (v: T) => boolean
  empty: ReactNode
  state: Status
  noun: string
}) {
  const [all, setAll] = useState(false)
  const displayed = all
    ? items
    : items.filter((v, i) => i === 0 || alwaysShow(v))
  const hidden = items.length - displayed.length
  return (
    <div role="cell" className={section}>
      <span className={cellName}>{heading}</span>
      {!items.length ? (
        <div className={cn(body, missing)}>
          {state === 'loading'
            ? 'Loading…'
            : state === 'unavailable'
              ? 'Unavailable'
              : empty}
        </div>
      ) : (
        displayed.map((m) => <div key={keyFor(m)}>{render(m)}</div>)
      )}
      {(hidden > 0 || all) && (
        <button
          type="button"
          className={cn(
            muted,
            'flex items-center gap-1 px-4 py-1.5 text-left hover:text-brand-main-50',
          )}
          aria-expanded={all}
          onClick={() => setAll(!all)}
        >
          <ChevronDown className={cn('size-3', all && 'rotate-180')} />
          {all
            ? 'Show less'
            : `Show ${hidden} more ${noun}${hidden === 1 ? '' : 's'}`}
        </button>
      )}
    </div>
  )
}

export function EvidenceCells({
  row,
  days,
  evaluationId,
  state,
}: {
  row: QualityRow
  days: number
  evaluationId?: string
  state: EvidenceState
}) {
  const { can } = usePermissions()
  const s = row.scorer
  const create = can('resource:create')
  const auto = automatic(s)
  return (
    <>
      <Evidence
        heading="On datasets"
        state={state.datasets}
        items={row.datasets}
        noun="result"
        keyFor={(m) => m.runId}
        render={(m) => <DatasetResult m={m} scorer={s} />}
        alwaysShow={(m) => !!datasetIssue(m)}
        empty={
          <>
            <p>{auto ? 'No dataset runs yet' : 'Graded by people'}</p>
            {auto &&
              create &&
              (evaluationId ? (
                <Link
                  className={link}
                  to="/evaluations/$evaluationId"
                  params={{ evaluationId }}
                >
                  Open eval
                </Link>
              ) : (
                <Link
                  className={link}
                  to="/evaluations/new"
                  search={{ scorer: s.id }}
                >
                  Use in an eval
                </Link>
              ))}
          </>
        }
      />
      <Evidence
        heading="On live traffic"
        state={state.live}
        items={row.live}
        noun="rule"
        keyFor={(v) => v.ruleId}
        render={(v) => <LiveResult result={v} scorer={s} days={days} />}
        alwaysShow={(v) => v.failed || v.flags > 0}
        empty={
          <>
            <p>
              {auto && !trafficScorer(s)
                ? 'Needs a reference answer'
                : 'No live scores'}
            </p>
            {trafficScorer(s) && create && (
              <Link
                className={link}
                to="/evaluations/online-evals"
                search={{ new: true, from: evaluationId, scorer: s.id }}
              >
                Score a sample
              </Link>
            )}
          </>
        }
      />
      <Evidence
        heading="By people"
        state={state.reviews}
        items={row.reviews}
        noun="queue"
        keyFor={(m) => m.queueId}
        render={(m) => <ReviewResult m={m} />}
        alwaysShow={(m) => m.waiting > 0}
        empty={
          <>
            <p>No recent grades</p>
            {create && (
              <Link
                className={link}
                to="/evaluations/annotation-queues/new"
                search={{ scorer: s.id }}
              >
                Set up review
              </Link>
            )}
          </>
        }
      />
    </>
  )
}
