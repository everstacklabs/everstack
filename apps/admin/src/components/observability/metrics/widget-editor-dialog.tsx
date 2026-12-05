import { useEffect, useState, type FormEvent, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import {
  evaluationInputClass,
  evaluationSelectContentClass,
  evaluationSelectTriggerClass,
} from '@/components/evaluations/evaluation-form'
import { DIMENSIONS, METRICS, supportsGroupBy, type DimensionId, type MetricId } from './catalog'
import { DEFAULT_TABLE_LIMIT, DEFAULT_TOPN_LIMIT, type WidgetSize, type WidgetSpec } from './widgets'
import {
  MAX_STAT_TILES,
  MAX_TABLE_LIMIT,
  MAX_TABLE_METRICS,
  MAX_TIMESERIES_METRICS,
  MAX_WIDGET_LIMIT,
  MAX_WIDGET_TITLE,
  POPULATION_LABELS,
  SIZE_OPTIONS,
  STAT_OPTIONS,
  VIZ_OPTIONS,
  dimensionsFor,
  draftToSpec,
  metricAllowedForViz,
  metricsByPopulation,
  runeLength,
  setDraftGroupBy,
  setDraftMetric,
  setDraftSortBy,
  setDraftTitle,
  setDraftViz,
  seriesMetricSelectable,
  statLabel,
  supportsErrorDrill,
  tableMetricSelectable,
  toggleDraftSeriesMetric,
  toggleDraftStat,
  toggleDraftTableMetric,
  type Viz,
  type WidgetDraft,
} from './widget-rules'

const {
  Checkbox,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Label,
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
  Switch,
} = ui

const VIZ_HELP: Record<Viz, string> = {
  kpi: 'A headline number with its trend.',
  timeseries: 'Up to four metrics over time, sharing one unit.',
  grouped: 'One metric over time, split by a dimension.',
  topn: 'One metric ranked by a dimension.',
  stat: 'A row of number tiles.',
  table: 'Several metrics side by side for the top groups of a dimension.',
}

const ALL_DIMENSIONS = Object.keys(DIMENSIONS) as DimensionId[]

export function WidgetEditorDialog({
  open,
  onOpenChange,
  initial,
  isNew,
  onSubmit,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  initial: WidgetDraft
  isNew: boolean
  onSubmit: (spec: WidgetSpec) => void
}) {
  const [draft, setDraft] = useState(initial)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (open) {
      setDraft(initial)
      setError(null)
    }
  }, [open, initial])

  const update = (next: WidgetDraft) => {
    setDraft(next)
    setError(null)
  }

  const submit = (e: FormEvent) => {
    e.preventDefault()
    const out = draftToSpec(draft)
    if ('error' in out) {
      setError(out.error)
      return
    }
    onSubmit(out.spec)
  }

  const titleLength = runeLength(draft.title.trim())

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="w-[560px] max-h-[90vh] overflow-y-auto border-brand-main-600 bg-brand-main-900 text-white light:text-brand-main-50">
        <form onSubmit={submit} className="space-y-4">
          <DialogHeader>
            <DialogTitle>{isNew ? 'Add widget' : 'Edit widget'}</DialogTitle>
            <DialogDescription className="text-xs text-white/50 light:text-black/50">
              Widgets follow the page's time range, filters and Compare switch.
            </DialogDescription>
          </DialogHeader>

          <Field label="Title" htmlFor="widget-title">
            <Input
              id="widget-title"
              value={draft.title}
              onChange={(e) => update(setDraftTitle(draft, e.target.value))}
              placeholder="Named after the metric until you type one"
              className={evaluationInputClass}
            />
            <div className="flex justify-end text-xs">
              <span className={titleLength > MAX_WIDGET_TITLE ? 'text-danger' : 'text-white/35 light:text-black/35'}>
                {titleLength}/{MAX_WIDGET_TITLE}
              </span>
            </div>
          </Field>

          <div className="grid grid-cols-2 gap-3">
            <Field label="Chart">
              <Select value={draft.viz} onValueChange={(v) => update(setDraftViz(draft, v as Viz))}>
                <SelectTrigger className={evaluationSelectTriggerClass}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent className={evaluationSelectContentClass}>
                  {VIZ_OPTIONS.map((o) => (
                    <SelectItem key={o.value} value={o.value}>
                      {o.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            <Field label="Width">
              <Select value={draft.size} onValueChange={(v) => update({ ...draft, size: v as WidgetSize })}>
                <SelectTrigger className={evaluationSelectTriggerClass}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent className={evaluationSelectContentClass}>
                  {SIZE_OPTIONS.map((o) => (
                    <SelectItem key={o.value} value={o.value}>
                      {o.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          </div>
          <p className="-mt-2 text-xs text-white/40 light:text-black/40">{VIZ_HELP[draft.viz]}</p>

          {draft.viz === 'kpi' && (
            <>
              <MetricSelect
                viz="kpi"
                value={draft.metric}
                onChange={(m) => update(setDraftMetric(draft, m))}
              />
              <SwitchRow
                label="Large number"
                checked={draft.large}
                onChange={(large) => update({ ...draft, large })}
              />
              {draft.metric && supportsErrorDrill(draft.metric) && (
                <SwitchRow
                  label="Open errored traces on click"
                  checked={draft.drill}
                  onChange={(drill) => update({ ...draft, drill })}
                />
              )}
            </>
          )}

          {draft.viz === 'timeseries' && (
            <>
              <Field label={`Metrics (${draft.metrics.length}/${MAX_TIMESERIES_METRICS})`}>
                <CheckList>
                  {metricsByPopulation().map((group) => (
                    <CheckGroup key={group.population} label={POPULATION_LABELS[group.population]}>
                      {group.metrics.map((m) => (
                        <CheckRow
                          key={m}
                          label={METRICS[m].label}
                          checked={draft.metrics.includes(m)}
                          disabled={!seriesMetricSelectable(draft, m)}
                          onChange={() => update(toggleDraftSeriesMetric(draft, m))}
                        />
                      ))}
                    </CheckGroup>
                  ))}
                </CheckList>
                <p className="text-xs text-white/40 light:text-black/40">
                  Lines share one axis, so metrics after the first must use its unit.
                </p>
              </Field>
              <SwitchRow
                label="Show the previous period when Compare is on"
                hint={draft.metrics.length > 1 ? 'Applies to single-metric charts only.' : undefined}
                checked={draft.compare}
                onChange={(compare) => update({ ...draft, compare })}
              />
            </>
          )}

          {(draft.viz === 'grouped' || draft.viz === 'topn') && (
            <>
              <MetricSelect
                viz={draft.viz}
                value={draft.metric}
                onChange={(m) => update(setDraftMetric(draft, m))}
              />
              <div className="grid grid-cols-2 gap-3">
                <Field label="Split by">
                  <Select
                    value={draft.groupBy ?? ''}
                    disabled={!draft.metric}
                    onValueChange={(v) => update(setDraftGroupBy(draft, v as DimensionId))}
                  >
                    <SelectTrigger className={evaluationSelectTriggerClass}>
                      <SelectValue placeholder={draft.metric ? 'Pick a dimension' : 'Pick a metric first'} />
                    </SelectTrigger>
                    <SelectContent className={evaluationSelectContentClass}>
                      {(draft.metric ? dimensionsFor(draft.metric) : []).map((d) => (
                        <SelectItem key={d} value={d}>
                          {DIMENSIONS[d].label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </Field>
                <LimitInput
                  value={draft.limit}
                  max={MAX_WIDGET_LIMIT}
                  onChange={(limit) => update({ ...draft, limit })}
                />
              </div>
              <p className="-mt-2 text-xs text-white/40 light:text-black/40">
                {draft.viz === 'topn'
                  ? `Up to ${MAX_WIDGET_LIMIT} rows; 0 shows ${DEFAULT_TOPN_LIMIT}.`
                  : `Up to ${MAX_WIDGET_LIMIT} groups; 0 uses the default.`}
              </p>
            </>
          )}

          {draft.viz === 'stat' && (
            <Field label={`Tiles (${draft.stats.length}/${MAX_STAT_TILES})`}>
              <CheckList>
                <div className="grid grid-cols-2 gap-x-3 gap-y-1">
                  {STAT_OPTIONS.map((s) => (
                    <CheckRow
                      key={s}
                      label={statLabel(s)}
                      checked={draft.stats.includes(s)}
                      disabled={!draft.stats.includes(s) && draft.stats.length >= MAX_STAT_TILES}
                      onChange={() => update(toggleDraftStat(draft, s))}
                    />
                  ))}
                </div>
              </CheckList>
            </Field>
          )}

          {draft.viz === 'table' && (
            <>
              <Field label="Split by">
                <Select
                  value={draft.groupBy ?? ''}
                  onValueChange={(v) => update(setDraftGroupBy(draft, v as DimensionId))}
                >
                  <SelectTrigger className={evaluationSelectTriggerClass}>
                    <SelectValue placeholder="Pick a dimension" />
                  </SelectTrigger>
                  <SelectContent className={evaluationSelectContentClass}>
                    {ALL_DIMENSIONS.map((d) => (
                      <SelectItem key={d} value={d}>
                        {DIMENSIONS[d].label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
              <Field label={`Columns (${draft.metrics.length}/${MAX_TABLE_METRICS})`}>
                {draft.groupBy ? (
                  <CheckList>
                    {metricsByPopulation((m) => supportsGroupBy(m, draft.groupBy!))
                      .filter((group) => group.metrics.length > 0)
                      .map((group) => (
                        <CheckGroup key={group.population} label={POPULATION_LABELS[group.population]}>
                          {group.metrics.map((m) => (
                            <CheckRow
                              key={m}
                              label={METRICS[m].label}
                              checked={draft.metrics.includes(m)}
                              disabled={!tableMetricSelectable(draft, m)}
                              onChange={() => update(toggleDraftTableMetric(draft, m))}
                            />
                          ))}
                        </CheckGroup>
                      ))}
                  </CheckList>
                ) : (
                  <p className="text-xs text-white/40 light:text-black/40">
                    Pick a dimension first; only metrics that split by it are listed.
                  </p>
                )}
              </Field>
              <div className="grid grid-cols-2 gap-3">
                <Field label="Sort by">
                  <Select
                    value={draft.sortBy ?? draft.metrics[0] ?? ''}
                    disabled={draft.metrics.length === 0}
                    onValueChange={(v) => update(setDraftSortBy(draft, v as MetricId))}
                  >
                    <SelectTrigger className={evaluationSelectTriggerClass}>
                      <SelectValue placeholder="Pick columns first" />
                    </SelectTrigger>
                    <SelectContent className={evaluationSelectContentClass}>
                      {draft.metrics.map((m) => (
                        <SelectItem key={m} value={m}>
                          {METRICS[m].label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </Field>
                <LimitInput
                  value={draft.limit}
                  max={MAX_TABLE_LIMIT}
                  onChange={(limit) => update({ ...draft, limit })}
                />
              </div>
              <p className="-mt-2 text-xs text-white/40 light:text-black/40">
                {`Up to ${MAX_TABLE_LIMIT} rows; 0 shows ${DEFAULT_TABLE_LIMIT}.`}
              </p>
            </>
          )}

          {error && <p className="text-xs text-danger">{error}</p>}

          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit">{isNew ? 'Add widget' : 'Apply'}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function Field({ label, htmlFor, children }: { label: string; htmlFor?: string; children: ReactNode }) {
  return (
    <div className="space-y-1.5">
      <Label htmlFor={htmlFor} className="text-brand-main-200">
        {label}
      </Label>
      {children}
    </div>
  )
}

function LimitInput({ value, max, onChange }: { value: number; max: number; onChange: (limit: number) => void }) {
  return (
    <Field label="Groups" htmlFor="widget-limit">
      <Input
        id="widget-limit"
        type="number"
        min={0}
        max={max}
        step={1}
        value={value}
        onChange={(e) => {
          const n = Math.trunc(Number(e.target.value))
          onChange(Number.isFinite(n) ? Math.min(max, Math.max(0, n)) : 0)
        }}
        className={evaluationInputClass}
      />
    </Field>
  )
}

function MetricSelect({
  viz,
  value,
  onChange,
}: {
  viz: Viz
  value: MetricId | null
  onChange: (metric: MetricId) => void
}) {
  return (
    <Field label="Metric">
      <Select value={value ?? ''} onValueChange={(v) => onChange(v as MetricId)}>
        <SelectTrigger className={evaluationSelectTriggerClass}>
          <SelectValue placeholder="Pick a metric" />
        </SelectTrigger>
        <SelectContent className={evaluationSelectContentClass}>
          {metricsByPopulation((m) => metricAllowedForViz(viz, m)).map((group) => (
            <SelectGroup key={group.population}>
              <SelectLabel>{POPULATION_LABELS[group.population]}</SelectLabel>
              {group.metrics.map((m) => (
                <SelectItem key={m} value={m}>
                  {METRICS[m].label}
                </SelectItem>
              ))}
            </SelectGroup>
          ))}
        </SelectContent>
      </Select>
    </Field>
  )
}

function SwitchRow({
  label,
  hint,
  checked,
  onChange,
}: {
  label: string
  hint?: string
  checked: boolean
  onChange: (checked: boolean) => void
}) {
  return (
    <label className="flex items-center justify-between gap-3 rounded border border-brand-main-600 bg-brand-main-800/50 px-3 py-2 text-xs text-white/80 light:text-black/80">
      <span>
        {label}
        {hint && <span className="block text-white/40 light:text-black/40">{hint}</span>}
      </span>
      <Switch checked={checked} onCheckedChange={onChange} />
    </label>
  )
}

function CheckList({ children }: { children: ReactNode }) {
  return (
    <div className="max-h-56 space-y-2 overflow-y-auto rounded border border-brand-main-600 bg-brand-main-900/60 p-2">
      {children}
    </div>
  )
}

function CheckGroup({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <div className="px-1 pb-1 text-xs font-medium text-white/50 light:text-black/50">{label}</div>
      <div className="grid grid-cols-2 gap-x-3 gap-y-1">{children}</div>
    </div>
  )
}

function CheckRow({
  label,
  checked,
  disabled,
  onChange,
}: {
  label: string
  checked: boolean
  disabled?: boolean
  onChange: () => void
}) {
  return (
    <label
      className={
        disabled
          ? 'flex cursor-not-allowed items-center gap-2 px-1 py-0.5 text-xs text-white/35 light:text-black/35'
          : 'flex cursor-pointer items-center gap-2 px-1 py-0.5 text-xs text-white/80 light:text-black/80'
      }
    >
      <Checkbox checked={checked} disabled={disabled} onCheckedChange={onChange} />
      {label}
    </label>
  )
}
