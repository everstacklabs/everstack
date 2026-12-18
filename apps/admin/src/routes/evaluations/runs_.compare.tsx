import { useState } from 'react'
import { createFileRoute, Link } from '@tanstack/react-router'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import {
  GitCompare,
  CircleAlert,
  ListX,
  ArrowLeft,
  ArrowLeftRight,
  Download,
  FileDiff,
} from 'lucide-react'
import { useCompareEvalRuns, useEvalRuns } from '@/hooks/evaluations/use-evals'
import { useOrganizationId } from '@/hooks/evaluations/use-evaluation-org'
import { listComparisonRows } from '@/server/evals'
import { replayMask } from '@/lib/replay-privacy'
import { CompareRunsButton } from '@/components/evaluations/eval-run-select-sheet'
import { EvaluationsGate } from '@/components/evaluations/overview-controls'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import {
  DetailHeading,
  QUIET_BUTTON,
} from '@/components/layout/shell/toolbar-controls'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import {
  ComparisonRows,
  AnswerDiff,
} from '@/components/evaluations/comparison-rows'
import { ComparisonSummary } from '@/components/evaluations/comparison-summary'
import {
  allComparisonRows,
  compareInputs,
  comparisonRunIds,
  type ComparisonView,
  type Measure,
  primaryMeasure,
  runName,
  type Report,
} from '@/components/evaluations/comparison'
import { Picker } from '@/components/evaluations/definition-fields'

const compareSearchSchema = z.object({
  runs: z.string().optional(),
  measure: z.string().optional(),
  change: z
    .enum(['worse', 'better', 'unchanged', 'unscored', 'all'])
    .optional()
    .catch(undefined),
  sort: z.enum(['drop', 'gain', 'row']).optional().catch(undefined),
})
export const Route = createFileRoute('/evaluations/runs_/compare')({
  component: () => (
    <EvaluationsGate>
      <ComparePage />
    </EvaluationsGate>
  ),
  validateSearch: compareSearchSchema,
})

function ComparePage() {
  const search = Route.useSearch()
  const ids = Array.from(
    new Set(
      (search.runs ?? '')
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean),
    ),
  )
  if (ids.length < 2)
    return (
      <>
        <PageToolbar>
          <DetailHeading
            backTo="/evaluations/runs"
            backLabel="Runs"
            title="Compare"
          />
        </PageToolbar>
        <ListEmpty
          icon={GitCompare}
          title="Compare two runs"
          action={<CompareRunsButton initialRunIds={ids} label="Pick runs" />}
        >
          Choose the earlier run first, then the one you want to check.
        </ListEmpty>
      </>
    )
  return <Comparison key={ids.join(',')} ids={ids} />
}

function Comparison({ ids }: { ids: string[] }) {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const [first, second] = ids
  const query = useCompareEvalRuns([first, second], { persist: true })
  const [diff, setDiff] = useState(false)
  const [legacyMeasure, setLegacyMeasure] = useState<string>()
  const [term, setTerm] = useState('')
  const report = query.data
  const a = report?.evalRuns[0],
    b = report?.evalRuns[1]
  const focus =
    (!search.measure && legacyMeasure
      ? report?.scorerResults.find((s) => s.name === legacyMeasure)
      : undefined) ??
    primaryMeasure(report?.scorerResults ?? [], search.measure)
  const pairSearch = (earlier: string, candidate: string) => ({
    runs: comparisonRunIds(ids, earlier, candidate),
    measure: focus?.scorerId || undefined,
  })
  // Keep user-entered text local. Only stable IDs and filter values belong in shared links.
  const onView = (measure?: Measure, view: ComparisonView = {}) => {
    setLegacyMeasure(measure?.scorerId ? undefined : measure?.name)
    void navigate({
      search: {
        runs: ids.join(','),
        measure: measure?.scorerId || undefined,
        ...view,
      },
      replace: true,
      resetScroll: false,
    })
  }
  const sameEvaluation = b?.evaluationId && b.evaluationId === a?.evaluationId
  const title =
    a && b
      ? `${runName(b)} against ${a.isBaseline ? 'the baseline, ' : ''}${runName(a).toLowerCase()}`
      : 'Compare runs'
  const backTo = sameEvaluation
    ? `/evaluations/${b.evaluationId}`
    : '/evaluations/runs'
  const backLabel = sameEvaluation ? b.name : 'All runs'
  const inputs = a && b ? compareInputs(a, b) : undefined
  const active = report?.evalRuns.some(
    (r) => r.status === 'pending' || r.status === 'running',
  )
  return (
    <div className="@container flex h-full min-w-0 flex-col text-[13px] text-brand-main-100">
      <PageToolbar>
        <div
          className="flex min-w-0 flex-1 items-center gap-1 md:hidden"
          {...replayMask}
        >
          <Link to={backTo} className={QUIET_BUTTON}>
            <ArrowLeft />
            <span className="sr-only">{backLabel}</span>
          </Link>
          <h1 className="truncate text-[13px] font-medium text-brand-main-50">
            {a && b ? `${runName(b)} vs ${runName(a).toLowerCase()}` : title}
          </h1>
        </div>
        <div className="hidden min-w-0 flex-1 basis-0 md:block">
          <DetailHeading backTo={backTo} backLabel={backLabel} title={title} />
        </div>
        <Link
          className={QUIET_BUTTON}
          to="/evaluations/runs/compare"
          search={pairSearch(second, first)}
        >
          <ArrowLeftRight />
          <span className="max-md:sr-only">Swap</span>
        </Link>
        {inputs && (inputs.prompt || inputs.settings) && (
          <button
            type="button"
            className={QUIET_BUTTON}
            onClick={() => setDiff(true)}
          >
            <FileDiff className="md:hidden" />
            <span className="max-md:sr-only">
              {inputs.prompt ? 'Prompt diff' : 'Settings diff'}
              {inputs.versions ? `, ${inputs.versions}` : ''}
            </span>
          </button>
        )}
        <CompareRunsButton
          appearance="quiet"
          label="Pick runs"
          initialRunIds={ids}
        />
        {report?.comparisonId && <ExportComparison report={report} />}
      </PageToolbar>
      <div className="min-h-0 flex-1 overflow-auto scrollbar-macos">
        {ids.length > 2 && (
          <ChoosePair
            ids={ids}
            a={first}
            b={second}
            onFirst={(id) => void navigate({ search: pairSearch(id, second) })}
            onSecond={(id) => void navigate({ search: pairSearch(first, id) })}
          />
        )}
        {query.isPending ? (
          <SkelRows label="Comparing runs" count={6} />
        ) : query.isError ? (
          <ListEmpty
            icon={CircleAlert}
            title="Could not compare these runs"
            action={
              <button
                className={QUIET_BUTTON}
                onClick={() => void query.refetch()}
              >
                Retry
              </button>
            }
          >
            {query.error.message}
          </ListEmpty>
        ) : !report || !a || !b ? (
          <ListEmpty icon={ListX} title="Run unavailable">
            Choose two runs from this workspace.
          </ListEmpty>
        ) : active ? (
          <div role="status" className="space-y-2 px-4 py-6">
            <p>
              Waiting for both runs to finish. This view updates automatically.
            </p>
            {[a, b].map((r) => (
              <Link
                key={r.id}
                to="/evaluations/runs/$runId"
                params={{ runId: r.id }}
                className="block underline underline-offset-4"
              >
                {runName(r)} · {r.completedItems + r.failedItems} of{' '}
                {r.totalItems} processed
              </Link>
            ))}
          </div>
        ) : (
          <>
            <ComparisonSummary
              report={report}
              focus={focus}
              onDiff={() => setDiff(true)}
              onFocus={onView}
            />
            {report.comparisonId ? (
              <ComparisonRows
                key={report.comparisonId + '-' + focus?.name}
                report={report}
                focus={focus}
                view={search}
                onView={onView}
                term={term}
                setTerm={setTerm}
              />
            ) : (
              <p className="p-4">
                The gateway returned a summary without paired answers.
              </p>
            )}
          </>
        )}
      </div>
      {diff && report && inputs && (
        <PromptChanges
          report={report}
          inputs={inputs}
          onClose={() => setDiff(false)}
        />
      )}
    </div>
  )
}

function ChoosePair({
  ids,
  a,
  b,
  onFirst,
  onSecond,
}: {
  ids: string[]
  a: string
  b: string
  onFirst: (id: string) => void
  onSecond: (id: string) => void
}) {
  const { data: runs } = useEvalRuns()
  const options = ids.map((id) => {
    const r = runs?.find((v) => v.id === id)
    return { id, label: r ? `${r.name} · ${runName(r)}` : id.slice(0, 8) }
  })
  return (
    <div
      className="flex flex-wrap items-center gap-2 border-b border-[var(--es-edge)] px-4 py-2"
      {...replayMask}
    >
      Earlier{' '}
      <Picker
        className="max-w-64"
        placeholder="Earlier run"
        value={a}
        options={options.filter((o) => o.id !== b)}
        onChange={onFirst}
      />
      Candidate{' '}
      <Picker
        className="max-w-64"
        placeholder="Candidate run"
        value={b}
        options={options.filter((o) => o.id !== a)}
        onChange={onSecond}
      />
    </div>
  )
}

function PromptChanges({
  report,
  inputs,
  onClose,
}: {
  report: Report
  inputs: ReturnType<typeof compareInputs>
  onClose: () => void
}) {
  const {
    Dialog,
    DialogContent,
    DialogHeader,
    DialogTitle,
    DialogDescription,
  } = ui
  return (
    <Dialog
      open
      onOpenChange={(v) => {
        if (!v) onClose()
      }}
    >
      <DialogContent
        className="flex max-h-[85dvh] flex-col sm:max-w-[min(920px,94vw)]"
        {...replayMask}
      >
        <DialogHeader>
          <DialogTitle>
            {inputs.prompt ? 'Prompt diff' : 'Settings diff'}
            {inputs.versions ? `, ${inputs.versions}` : ''}
          </DialogTitle>
          <DialogDescription>
            Saved with these runs. Removed text is crossed out and new text is
            underlined.
          </DialogDescription>
        </DialogHeader>
        <div className="grid min-h-0 gap-4 overflow-y-auto scrollbar-macos md:grid-cols-2">
          {report.evalRuns.map((r, i) => (
            <div key={r.id} className="min-w-0 space-y-2">
              <h3 className="text-[13px] font-medium text-brand-main-50">
                {runName(r)} · {r.evalTargetId}
              </h3>
              {inputs.prompt && (
                <pre className="whitespace-pre-wrap break-words font-mono text-xs leading-5 text-brand-main-100">
                  <AnswerDiff
                    a={inputs.templateA || 'From dataset input'}
                    b={inputs.templateB || 'From dataset input'}
                    side={i ? 'candidate' : 'baseline'}
                  />
                </pre>
              )}
              {inputs.settings && (
                <pre className="whitespace-pre-wrap break-words border-t border-[var(--es-edge)] pt-3 font-mono text-xs leading-5">
                  <AnswerDiff
                    a={inputs.settingsA}
                    b={inputs.settingsB}
                    side={i ? 'candidate' : 'baseline'}
                  />
                </pre>
              )}
            </div>
          ))}
        </div>
      </DialogContent>
    </Dialog>
  )
}

function ExportComparison({ report }: { report: Report }) {
  const tenantId = useOrganizationId()
  const [busy, setBusy] = useState(false)
  const save = async () => {
    setBusy(true)
    try {
      const rows = await allComparisonRows(report.comparisonId, (offset) =>
        listComparisonRows({
          tenantId,
          comparisonId: report.comparisonId,
          offset,
          limit: 100,
        }),
      )
      const content = JSON.stringify(
        {
          comparisonId: report.comparisonId,
          runIds: report.evalRuns.map((r) => r.id),
          matchMode: report.matchMode,
          overall: report.overall,
          scorerResults: report.scorerResults,
          rows,
        },
        (key, value) =>
          key === '$typeName'
            ? undefined
            : typeof value === 'bigint'
              ? String(value)
              : value,
        2,
      )
      const a = document.createElement('a')
      const url = URL.createObjectURL(
        new Blob([content], { type: 'application/json' }),
      )
      a.download = `comparison-${report.comparisonId}.json`
      a.href = url
      document.body.appendChild(a)
      a.click()
      a.remove()
      setTimeout(() => URL.revokeObjectURL(url), 1000)
    } catch (err) {
      toast.error(
        err instanceof Error
          ? err.message
          : 'Could not export this comparison.',
      )
    } finally {
      setBusy(false)
    }
  }
  return (
    <button
      type="button"
      className={QUIET_BUTTON}
      onClick={() => void save()}
      disabled={busy}
    >
      <Download className="md:hidden" />
      <span className="max-md:sr-only">{busy ? 'Exporting…' : 'Export'}</span>
    </button>
  )
}
