import { SkelBlock } from '@everstack/ui/rows'
import { LIST_EMPTY_CLASS } from '@/components/layout/shell/list-empty'
import type { ReactNode } from 'react'
import { RotateCw, Target, TriangleAlert } from 'lucide-react'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import type { DeltaBadge } from '../metrics/delta'
import { DeltaPill, WidgetError, WidgetTitle } from '../metrics/time-chart'
import type { OutcomeGranularity } from './window'
import type { ScoreChange } from './scores'

const { Button, Card, CardContent } = ui

/** What every Outcomes panel needs from the page. */
export type OutcomesContext = {
  /** The page clock's window; data may trail it by one tick. */
  window: { start: string; end: string }
  agentId?: string
  /** The agent's registered name, when its id resolves to one. */
  agentName?: string
  granularity: OutcomeGranularity
  compare: boolean
  nowMs: number
  /** Opens agent runs in Traces for the window, or for one bucket of it. */
  openTraces: (range?: { start: string; end: string }) => void
  /** Opens one score in the score explorer. */
  openScore: (name: string) => void
}

export type ValueState = 'loading' | 'error' | 'ready'

export function changeBadge(change: ScoreChange | null): DeltaBadge | null {
  return change ? { kind: 'change', text: change.text, tone: change.tone } : null
}

/** A headline number without a chart, as on the Metrics page. */
export function StatTile({
  label,
  info,
  state,
  value,
  sub,
  badge,
  onRetry,
}: {
  label: string
  info: string
  state: ValueState
  value: string
  sub?: string
  badge: DeltaBadge | null
  onRetry: () => void
}) {
  return (
    <Card className="h-full rounded border-brand-main-700 bg-brand-main-950/80">
      <CardContent className="px-3">
        <WidgetTitle title={label} info={info} />
        <div className="mt-1 flex min-h-6 flex-wrap items-center gap-x-2 gap-y-1">
          {state === 'loading' ? (
            <SkelBlock className="h-5 w-16" />
          ) : state === 'error' ? (
            <WidgetError compact onRetry={onRetry} />
          ) : (
            <>
              <span className="font-mono text-lg font-semibold text-white light:text-brand-main-50">
                {value}
              </span>
              <DeltaPill badge={badge} />
              {sub && <span className="text-[10px] text-brand-main-450">{sub}</span>}
            </>
          )}
        </div>
      </CardContent>
    </Card>
  )
}

export function Panel({
  title,
  info,
  aside,
  children,
  className,
}: {
  title: string
  info?: string
  aside?: ReactNode
  children: ReactNode
  className?: string
}) {
  return (
    <Card className={cn('h-full rounded border-brand-main-700 bg-brand-main-950/80', className)}>
      <CardContent className="px-3">
        <div className="mb-2 flex items-center justify-between gap-3">
          <WidgetTitle title={title} info={info} />
          {aside}
        </div>
        {children}
      </CardContent>
    </Card>
  )
}

function PageMessage({
  icon,
  title,
  children,
  action,
}: {
  icon: ReactNode
  title: string
  children: ReactNode
  action?: ReactNode
}) {
  return (
    <div className={LIST_EMPTY_CLASS}>
      <div className="mb-3 grid size-9 place-items-center rounded-lg bg-[var(--es-control-bg)] text-brand-main-300 shadow-[inset_0_0_0_0.5px_var(--es-edge)]">
        {icon}
      </div>
      <h3 className="mb-1 text-sm font-medium text-brand-main-50">{title}</h3>
      <div className="max-w-lg text-balance text-sm text-brand-main-200">{children}</div>
      {action && <div className="mt-4">{action}</div>}
    </div>
  )
}

export function OutcomesEmpty({
  agentLabel,
  previousRuns,
  onClearAgent,
}: {
  agentLabel?: string
  previousRuns: number
  onClearAgent: () => void
}) {
  return (
    <PageMessage
      icon={<Target className="size-4" />}
      title={agentLabel ? `No outcome scores for ${agentLabel} in this range` : 'No outcome scores in this range'}
      action={
        agentLabel ? (
          <Button variant="outline" size="sm" className="h-8 text-xs" onClick={onClearAgent}>
            Show all agents
          </Button>
        ) : undefined
      }
    >
      <p>
        Outcomes come from the autoscorer, which scores every agent run as it finishes: whether it
        completed, how its tool calls went, whether it stayed inside policy, looped or stalled, and
        how its sandbox commands ran. Run an agent, or pick a longer time range.
      </p>
      {previousRuns > 0 && (
        <p className="mt-2">
          The period before this one has {previousRuns.toLocaleString('en-US')} scored runs.
        </p>
      )}
    </PageMessage>
  )
}

export function OutcomesError({ onRetry }: { onRetry: () => void }) {
  return (
    <PageMessage
      icon={<TriangleAlert className="size-6 text-danger" />}
      title="Could not load outcomes"
      action={
        <Button variant="outline" size="sm" className="h-8 gap-1.5 text-xs" onClick={onRetry}>
          <RotateCw className="size-3.5" />
          Retry
        </Button>
      }
    >
      <p>The outcome scores for this range did not load. Check that the gateway is reachable and try again.</p>
    </PageMessage>
  )
}

export function SkeletonGrid({ count, height }: { count: number; height: number }) {
  return (
    <div role="status" aria-label="Loading outcomes" className="grid grid-cols-1 gap-3 p-3 md:grid-cols-2 xl:grid-cols-3">
      {Array.from({ length: count }, (_, i) => (
        <div key={i} style={{ height }}>
          <SkelBlock className="size-full rounded-lg" />
        </div>
      ))}
    </div>
  )
}
