import { useMemo, useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Button, Input } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import {
  ArrowLeftRight,
  CircleAlert,
  FlaskConical,
  GitCompare,
  X,
} from 'lucide-react'
import { formatTimestamp } from '@everstack/utils/functions/index'
import { cn } from '@everstack/utils/functions/cn'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import {
  QUIET_BUTTON,
  QuietIconButton,
} from '@/components/layout/shell/toolbar-controls'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { useDatasets } from '@/hooks/evaluations/use-datasets'
import { useEvalRuns } from '@/hooks/evaluations/use-evals'
import { replayMask } from '@/lib/replay-privacy'
import { runName } from './comparison'
import { fieldClass, fieldHint } from './definition-fields'
import {
  evaluationSheetContentClass,
  evaluationSheetSplitFooterClass,
} from './evaluation-form'
import { runOutcome, targetName, triggerText } from './outcomes'

const {
  Sheet,
  SheetBody,
  SheetContent,
  SheetFooter,
  SheetHeader,
  SheetTitle,
  SheetDescription,
} = ui
type CompareRunsButtonProps = {
  initialRunIds?: string[]
  label?: string
  variant?: string
  appearance?: 'button' | 'quiet'
}

export function CompareRunsButton({
  initialRunIds = [],
  label = 'Compare',
  variant = 'outline',
  appearance = 'button',
}: CompareRunsButtonProps) {
  const gate = useFeatureGate(FeatureKey.EVALUATIONS)
  const [open, setOpen] = useState(false)
  if (gate.isBlocked) return null
  return (
    <>
      {appearance === 'quiet' ? (
        <button
          type="button"
          onClick={() => setOpen(true)}
          aria-label="Choose runs to compare"
          className={QUIET_BUTTON}
        >
          <GitCompare aria-hidden />
          <span className="max-md:hidden">{label}</span>
        </button>
      ) : (
        <Button variant={variant} onClick={() => setOpen(true)}>
          <GitCompare className="mr-1.5 size-3.5" />
          {label}
        </Button>
      )}
      <Sheet open={open} onOpenChange={setOpen}>
        {open && (
          <RunSelection initial={initialRunIds} close={() => setOpen(false)} />
        )}
      </Sheet>
    </>
  )
}

function RunSelection({
  initial,
  close,
}: {
  initial: string[]
  close: () => void
}) {
  const navigate = useNavigate()
  const query = useEvalRuns()
  const { data: datasets } = useDatasets()
  const [selected, setSelected] = useState(initial)
  const [term, setTerm] = useState('')
  const [limit, setLimit] = useState(40)
  const names = useMemo(
    () => new Map(datasets?.map((d) => [d.id, d.name])),
    [datasets],
  )
  const byId = useMemo(
    () => new Map(query.data?.map((r) => [r.id, r])),
    [query.data],
  )
  const filter = term.trim().toLowerCase()
  const matches = useMemo(
    () =>
      (query.data ?? []).filter(
        (r) =>
          !filter ||
          [
            r.name,
            runName(r),
            names.get(r.datasetId),
            targetName(r),
            triggerText(r),
            r.isBaseline ? 'baseline' : '',
            r.id,
          ]
            .join(' ')
            .toLowerCase()
            .includes(filter),
      ),
    [query.data, names, filter],
  )
  const selectedSet = new Set(selected)
  const toggle = (id: string) =>
    setSelected((prev) =>
      prev.includes(id) ? prev.filter((r) => r !== id) : [...prev, id],
    )
  const [first, second, ...others] = selected
  const reference = byId.get(first)
  const candidate = byId.get(second)
  const ready = !!reference && !!candidate
  const crossDataset = ready && reference.datasetId !== candidate.datasetId

  return (
    <SheetContent
      side="right"
      className={`${evaluationSheetContentClass} sm:max-w-[560px]`}
    >
      <SheetHeader>
        <SheetTitle>Choose runs to compare</SheetTitle>
        <SheetDescription className="sr-only">
          Pick the reference run first and the candidate second. You can switch
          between any additional runs on the comparison page.
        </SheetDescription>
      </SheetHeader>
      <div className="space-y-2 border-b border-[var(--es-edge)] px-4 py-3 sm:px-6">
        <div {...replayMask} className="flex items-center gap-2">
          <div className="min-w-0 flex-1">
            {['Reference', 'Candidate'].map((label, index) => {
              const id = selected[index]
              const run = byId.get(id)
              return (
                <div
                  key={label}
                  className="flex min-h-8 items-center gap-2 text-[13px]"
                >
                  <span className="w-[4.5rem] shrink-0 text-xs text-brand-main-300">
                    {label}
                  </span>
                  {run ? (
                    <>
                      <span className="truncate">{run.name}</span>
                      <span className="shrink-0 font-medium">
                        {runName(run)}
                      </span>
                    </>
                  ) : (
                    <span className="truncate text-brand-main-400">
                      {id
                        ? query.isPending
                          ? 'Looking up run…'
                          : 'Unavailable run'
                        : index
                          ? 'Choose a run to check'
                          : 'Choose a run to compare against'}
                    </span>
                  )}
                  {id && (
                    <QuietIconButton
                      label={index ? 'Remove candidate' : 'Remove reference'}
                      icon={<X />}
                      onClick={() => toggle(id)}
                      className="ml-auto"
                    />
                  )}
                </div>
              )
            })}
          </div>
          <QuietIconButton
            label="Swap reference and candidate"
            icon={<ArrowLeftRight />}
            disabled={!ready}
            onClick={() => setSelected([second, first, ...others])}
          />
        </div>
        <p className={fieldHint}>
          {crossDataset
            ? 'Different datasets. Only identical inputs can be paired.'
            : ready
              ? 'Examples are matched by row ID.'
              : 'Select two runs. The order sets the direction of the change.'}
          {others.length > 0 &&
            ` You can switch among all ${selected.length} runs in Compare.`}
        </p>
        <Input
          type="search"
          aria-label="Search runs"
          placeholder="Search runs, datasets, models or prompts"
          value={term}
          onChange={(e) => {
            setTerm(e.target.value)
            setLimit(40)
          }}
          className={fieldClass}
        />
      </div>
      <SheetBody
        {...replayMask}
        className="min-h-0 flex-1 overflow-auto px-0 scrollbar-macos"
      >
        {query.isPending ? (
          <SkelRows count={6} label="Loading runs" />
        ) : query.isError ? (
          <ListEmpty
            icon={CircleAlert}
            title="Could not load runs"
            action={
              <Button
                size="sm"
                variant="outline"
                onClick={() => void query.refetch()}
              >
                Retry
              </Button>
            }
          />
        ) : !matches.length ? (
          <ListEmpty
            icon={FlaskConical}
            title={filter ? 'No matching runs' : 'No evaluation runs'}
          >
            {filter
              ? 'Try a different search.'
              : 'Start a run to compare its results here.'}
          </ListEmpty>
        ) : (
          <>
            {matches.slice(0, limit).map((run) => {
              const checked = selectedSet.has(run.id)
              const dataset = names.get(run.datasetId)
              return (
                <label
                  key={run.id}
                  className={cn(
                    'flex cursor-pointer items-start gap-2.5 border-b border-[var(--es-edge)] px-4 py-2.5 text-[13px] text-brand-main-100 hover:bg-[var(--es-hover)] sm:px-6',
                    checked && 'bg-[var(--es-hover)]',
                  )}
                >
                  <input
                    type="checkbox"
                    checked={checked}
                    onChange={() => toggle(run.id)}
                    className="mt-0.5 size-3.5 shrink-0 accent-brand-main-50"
                  />
                  <span className="min-w-0 flex-1 space-y-0.5">
                    <span className="flex items-center gap-2">
                      <span className="truncate font-medium text-brand-main-50">
                        {run.name}
                      </span>
                      <span className="shrink-0">{runName(run)}</span>
                      {run.isBaseline && (
                        <span className="text-xs text-brand-main-300">
                          Baseline
                        </span>
                      )}
                    </span>
                    <span className={`${fieldHint} block truncate`}>
                      {[dataset, targetName(run)].filter(Boolean).join(' · ')}
                    </span>
                    <span className={`${fieldHint} block`}>
                      {[
                        triggerText(run),
                        runOutcome(run).label,
                        run.createdAt && formatTimestamp(run.createdAt),
                      ]
                        .filter(Boolean)
                        .join(' · ')}
                    </span>
                  </span>
                </label>
              )
            })}
            {limit < matches.length && (
              <button
                type="button"
                className={`${QUIET_BUTTON} mx-4 my-2`}
                onClick={() => setLimit((n) => n + 40)}
              >
                Show {Math.min(40, matches.length - limit)} more
              </button>
            )}
          </>
        )}
      </SheetBody>
      <SheetFooter
        className={`${evaluationSheetSplitFooterClass} flex-wrap px-4 sm:px-6`}
      >
        <button
          type="button"
          className={QUIET_BUTTON}
          onClick={() => setSelected([])}
          disabled={!selected.length}
        >
          Clear selection
        </button>
        <div className="ml-auto flex gap-2">
          <Button variant="outline" onClick={close}>
            Cancel
          </Button>
          <Button
            disabled={!ready}
            onClick={() => {
              if (!ready) return
              void navigate({
                to: '/evaluations/runs/compare',
                search: { runs: selected.join(',') },
              })
              close()
            }}
          >
            Compare{selected.length ? ` (${selected.length})` : ''}
          </Button>
        </div>
      </SheetFooter>
    </SheetContent>
  )
}
