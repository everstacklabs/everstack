import { type OutcomesContext, type ValueState } from './outcome-ui'
import { ScoreChartCard } from './score-chart-card'
import {
  CATEGORY_DESCRIPTIONS,
  CATEGORY_LABELS,
  CATEGORY_ORDER,
  scoreInfo,
  seriesAggregation,
  type ScoreRow,
} from './scores'

/** Every score over time, grouped by what it measures. */
export function TrendsTab({
  ctx,
  rows,
  valueState,
  onRetry,
}: {
  ctx: OutcomesContext
  rows: ScoreRow[]
  valueState: ValueState
  onRetry: () => void
}) {
  const sections = CATEGORY_ORDER.map((category) => ({
    category,
    rows: rows.filter((r) => r.def.category === category),
  })).filter((s) => s.rows.length > 0)

  return (
    <div className="space-y-5 p-3">
      {sections.map((section) => (
        <section key={section.category}>
          <div className="mb-2 flex items-baseline gap-2 px-0.5">
            <h2 className="text-sm font-medium text-white light:text-brand-main-50">
              {CATEGORY_LABELS[section.category]}
            </h2>
            <span className="text-xs text-white/40 light:text-black/40">
              {CATEGORY_DESCRIPTIONS[section.category]}
            </span>
          </div>
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
            {section.rows.map((row) => (
              <ScoreChartCard
                key={row.name}
                ctx={ctx}
                scoreName={row.name}
                aggregation={seriesAggregation(row.dataType)}
                def={row.def}
                value={row.value}
                valueState={valueState}
                change={row.change}
                info={scoreInfo(row.def, row.samples)}
                height={140}
                maxTicks={4}
                onRetryValue={onRetry}
              />
            ))}
          </div>
        </section>
      ))}
    </div>
  )
}
