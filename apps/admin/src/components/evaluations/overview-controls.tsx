import { Link } from '@tanstack/react-router'
import { useState, type ReactNode } from 'react'
import { cn } from '@everstack/utils/functions/cn'
import { RelativeTime } from '@everstack/admin-core'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { VIEW_TAB } from '@/components/layout/shell/page-views'
import type { Evaluation } from '@/server/evals'
import { countLabel, type Outcome } from './outcomes'

export function EvaluationsGate({ children }: { children: ReactNode }) {
  const gate = useFeatureGate(FeatureKey.EVALUATIONS)
  if (gate.isBlocked)
    return (
      <FeatureGateBanner
        featureName="Evaluations"
        description="Test prompts and models, compare results and review responses."
        requiredTier="Pro"
        upgradeUrl={gate.upgradeUrl}
        isCE={gate.isCE}
      />
    )
  return children
}

type View = 'quality' | 'needs' | 'saved' | 'attention' | 'runs' | 'live'

export function EvaluationViews({
  view,
  attention,
  total,
  filters,
}: {
  view: View
  attention?: number
  total?: number
  filters?: { days?: number; evaluation?: string }
}) {
  const tab = (selected: boolean) =>
    cn(VIEW_TAB, selected && 'bg-[var(--es-press)] text-brand-main-50')
  const saved = view === 'saved' || view === 'attention'
  const quality = view === 'quality' || view === 'needs'
  return (
    <nav
      aria-label="Evaluation views"
      className="flex min-w-0 items-center gap-0.5 overflow-x-auto scrollbar-hide"
    >
      <Link
        className={tab(view === 'quality')}
        to="/evaluations"
        search={{ ...filters }}
        aria-current={view === 'quality' ? 'page' : undefined}
      >
        Quality
        {total !== undefined && (
          <span className="text-xs tabular-nums text-brand-main-300">
            {total}
          </span>
        )}
      </Link>
      {quality && (
        <Link
          className={tab(view === 'needs')}
          to="/evaluations"
          search={{ ...filters, view: 'needs' }}
          aria-current={view === 'needs' ? 'page' : undefined}
        >
          Needs you
          {attention !== undefined && (
            <span
              className={cn(
                'text-xs tabular-nums',
                attention > 0 ? 'text-warning' : 'text-brand-main-300',
              )}
            >
              {attention}
            </span>
          )}
        </Link>
      )}
      <Link
        className={tab(view === 'saved')}
        to="/evaluations"
        search={{ view: 'saved' }}
        aria-current={view === 'saved' ? 'page' : undefined}
      >
        Saved evals
      </Link>
      {saved && (
        <Link
          className={tab(view === 'attention')}
          to="/evaluations"
          search={{ view: 'attention' }}
          aria-current={view === 'attention' ? 'page' : undefined}
        >
          Needs attention
          {!!attention && (
            <span className="text-xs tabular-nums text-danger">
              {attention}
            </span>
          )}
        </Link>
      )}
      <Link
        className={tab(view === 'runs')}
        to="/evaluations/runs"
        aria-current={view === 'runs' ? 'page' : undefined}
      >
        All runs
      </Link>
      <Link
        className={tab(view === 'live')}
        to="/evaluations/online-evals"
        aria-current={view === 'live' ? 'page' : undefined}
      >
        Live traffic
      </Link>
    </nav>
  )
}

export function OutcomeLabel({ result }: { result: Outcome }) {
  return (
    <span
      className={cn(
        'inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap font-medium text-[13px]',
        result.tone === 'bad'
          ? 'text-danger'
          : result.tone === 'caution'
            ? 'text-warning'
            : result.tone === 'muted'
              ? 'text-brand-main-400'
              : 'text-brand-main-100',
      )}
    >
      <span
        aria-hidden
        className={cn(
          'size-1.5 rounded-full bg-current',
          result.tone === 'active' && 'motion-safe:animate-pulse',
          result.tone === 'normal' && 'bg-brand-main-400',
        )}
      />
      {result.label}
    </span>
  )
}

export function ActivityStrip({ evaluation }: { evaluation: Evaluation }) {
  const [focused, setFocused] = useState<number>()
  const points = evaluation.recentRuns
  const selected = focused === undefined ? undefined : points[focused]
  if (!points.length)
    return <span className="text-brand-main-400">No runs</span>
  const status = (p: (typeof points)[number]) =>
    p.belowMinimum ? 'Below minimum' : p.hasRegression ? 'Regressed' : p.status
  return (
    <div className="relative z-[1] flex w-fit min-w-0 flex-col gap-0.5 text-xs text-brand-main-300">
      <div
        className="flex h-5 items-center"
        onMouseLeave={() => setFocused(undefined)}
      >
        {Array.from({ length: 12 - points.length }, (_, i) => (
          <span
            className="mx-px h-1 w-1 rounded-sm bg-[var(--es-edge-strong)]"
            key={i}
          />
        ))}
        {points.map((p, i) => (
          <Link
            key={p.id}
            to="/evaluations/runs/$runId"
            params={{ runId: p.id }}
            onMouseEnter={() => setFocused(i)}
            onFocus={() => setFocused(i)}
            onBlur={() => setFocused(undefined)}
            className="flex h-5 items-center px-px outline-none focus-visible:ring-1 focus-visible:ring-[var(--es-focus)]"
          >
            <span
              className={cn(
                'h-3 w-1 rounded-[1px] transition-[height]',
                focused === i && 'h-[18px]',
                p.hasRegression || p.belowMinimum || p.status === 'failed'
                  ? 'bg-danger'
                  : p.status === 'completed'
                    ? 'bg-brand-main-400'
                    : 'bg-[var(--es-edge-strong)]',
              )}
            />
            <span className="sr-only">
              Run {p.runNumber || evaluation.runCount - points.length + i + 1},{' '}
              {status(p)}
            </span>
          </Link>
        ))}
      </div>
      <span className="truncate">
        {selected ? (
          <>
            {status(selected)} · <RelativeTime value={selected.createdAt} />
          </>
        ) : (
          countLabel(evaluation.runCount, 'run')
        )}
      </span>
    </div>
  )
}
