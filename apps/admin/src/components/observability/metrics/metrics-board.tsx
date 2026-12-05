import type { ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { MetricWidget, type WidgetContext } from './metric-widget'
import {
  isWidgetVisible,
  type WidgetSize,
  type WidgetSpec,
  type WidgetVisibility,
} from './widgets'

const { TooltipProvider } = ui

const SIZE_CLASS: Record<WidgetSize, string> = {
  full: 'md:col-span-12',
  half: 'md:col-span-6',
  third: 'md:col-span-6 xl:col-span-4',
  quarter: 'md:col-span-6 xl:col-span-3',
}

/** The 12-column grid every board uses: built-in tabs and custom dashboards. */
export function BoardGrid({ children }: { children: ReactNode }) {
  return (
    <TooltipProvider>
      <div className="grid grid-cols-1 gap-3 p-3 md:grid-cols-12">{children}</div>
    </TooltipProvider>
  )
}

export function BoardCell({ size, children }: { size?: WidgetSize; children: ReactNode }) {
  return <div className={cn('min-w-0', SIZE_CLASS[size ?? 'full'])}>{children}</div>
}

/**
 * Renders a list of widget specs. Hidden widgets are not mounted, so they
 * fetch nothing; visible ones each own their query, loading and error state.
 */
export function MetricsBoard({
  specs,
  visibility,
  ctx,
}: {
  specs: WidgetSpec[]
  visibility: WidgetVisibility
  ctx: WidgetContext
}) {
  const shown = specs.filter((s) => isWidgetVisible(visibility, s.id))
  return (
    <BoardGrid>
      {shown.map((spec) => (
        <BoardCell key={spec.id} size={spec.size}>
          <MetricWidget spec={spec} ctx={ctx} />
        </BoardCell>
      ))}
      {shown.length === 0 && (
        <div className="col-span-full py-16 text-center text-xs text-white/40 light:text-black/40">
          All graphs on this tab are hidden. Turn them back on from the Graphs menu.
        </div>
      )}
    </BoardGrid>
  )
}
