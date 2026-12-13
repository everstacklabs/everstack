import { useState } from 'react'
import { Input, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import {
  usePopulateFromSource,
  usePopulateFromTraces,
} from '@/hooks/evaluations/use-annotations'
import { useDatasets } from '@/hooks/evaluations/use-datasets'
import { useEvalRuns } from '@/hooks/evaluations/use-evals'
import { PageViews } from '@/components/layout/shell/page-views'
import {
  PrimaryAction,
  QUIET_BUTTON,
} from '@/components/layout/shell/toolbar-controls'
import { replayMask } from '@/lib/replay-privacy'
import { fieldClass, fieldHint, Picker } from './definition-fields'
import {
  EvaluationField,
  evaluationSheetBodyClass,
  evaluationSheetContentClass,
  evaluationSheetFooterClass,
} from './evaluation-form'

const { Sheet, SheetBody, SheetContent, SheetFooter, SheetHeader, SheetTitle } =
  ui

type Source = 'run' | 'dataset' | 'traces'
export function PopulateQueueSheet({
  queueId,
  open,
  onOpenChange: setOpen,
}: {
  queueId: string
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const [tab, setTab] = useState<Source>('run')
  const [model, setModel] = useState('')
  const [provider, setProvider] = useState('')
  const [status, setStatus] = useState('all')
  const [hours, setHours] = useState('24')
  const [limit, setLimit] = useState('100')
  const [datasetId, setDatasetId] = useState('')
  const [runId, setRunId] = useState('')
  const [selection, setSelection] = useState<'all' | 'zero'>('all')
  const traces = usePopulateFromTraces()
  const source = usePopulateFromSource()
  const runs = useEvalRuns()
  const datasets = useDatasets()
  const available = (runs.data ?? []).filter((r) => r.completedItems > 0)
  const busy = traces.isPending || source.isPending
  const maxItems = Number(limit)
  const valid = Number.isInteger(maxItems) && maxItems >= 1 && maxItems <= 1000
  const disabled =
    busy ||
    !valid ||
    !queueId ||
    (tab === 'run' && !runId) ||
    (tab === 'dataset' && !datasetId)
  const add = async () => {
    if (disabled) return
    try {
      const { addedCount } =
        tab === 'traces'
          ? await traces.mutateAsync({
              queueId,
              maxItems,
              traceFilter: JSON.stringify({
                model: model.trim() || undefined,
                provider: provider.trim() || undefined,
                status_code: status === 'all' ? undefined : status,
                start_time: new Date(
                  Date.now() - Number(hours) * 3600_000,
                ).toISOString(),
              }),
            })
          : await source.mutateAsync({
              queueId,
              maxItems,
              ...(tab === 'run'
                ? { evalRunId: runId, zeroScores: selection === 'zero' }
                : { datasetId }),
            })
      if (!addedCount) {
        toast.info(
          tab === 'dataset'
            ? 'No new linked traces in this dataset.'
            : 'No new responses match your selection.',
        )
        return
      }
      toast.success(
        `Added ${addedCount} ${addedCount === 1 ? 'response' : 'responses'} to review`,
      )
      setOpen(false)
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : 'Could not add responses.',
      )
    }
  }
  return (
    <Sheet open={open} onOpenChange={setOpen}>
      <SheetContent
        side="right"
        className={`${evaluationSheetContentClass} sm:max-w-[490px]`}
      >
        <SheetHeader>
          <SheetTitle>Add responses to review</SheetTitle>
          <ui.SheetDescription className="sr-only">
            Choose an evaluation run, live traces or a dataset to send to this
            queue.
          </ui.SheetDescription>
        </SheetHeader>
        <SheetBody className={evaluationSheetBodyClass}>
          <PageViews
            label="Response source"
            value={tab}
            onChange={setTab}
            tabs={[
              { key: 'run', label: 'Eval run' },
              { key: 'traces', label: 'Live traces' },
              { key: 'dataset', label: 'Dataset' },
            ]}
          />
          <div {...replayMask} className="space-y-5">
            {tab === 'run' && (
              <>
                <EvaluationField label="Recent run">
                  <Picker
                    className="w-full"
                    value={runId}
                    onChange={setRunId}
                    placeholder="Choose a run"
                    options={available.map((r) => ({
                      id: r.id,
                      label: `${r.name} · ${r.runNumber ? `Run ${r.runNumber}` : r.id.slice(-6)} · ${r.completedItems} completed`,
                    }))}
                  />
                  {runs.isError ? (
                    <p role="alert" className={fieldHint}>
                      Could not load runs.{' '}
                      <button
                        className="underline"
                        onClick={() => void runs.refetch()}
                      >
                        Retry
                      </button>
                    </p>
                  ) : (
                    !available.length && (
                      <p className={fieldHint}>
                        {runs.isPending
                          ? 'Loading runs…'
                          : 'No recent runs have completed responses.'}
                      </p>
                    )
                  )}
                </EvaluationField>
                <EvaluationField label="Which responses">
                  <PageViews
                    label="Run responses"
                    value={selection}
                    onChange={setSelection}
                    tabs={[
                      { key: 'all', label: 'All completed' },
                      { key: 'zero', label: 'Zero or false' },
                    ]}
                  />
                  <p className={fieldHint}>
                    {selection === 'zero'
                      ? 'Only answers with at least one zero or false score. '
                      : ''}
                    Reviewers can see the input, output, and reference answer.
                  </p>
                </EvaluationField>
              </>
            )}
            {tab === 'dataset' && (
              <EvaluationField label="Dataset">
                <Picker
                  className="w-full"
                  value={datasetId}
                  onChange={setDatasetId}
                  placeholder="Choose a dataset"
                  options={(datasets.data ?? []).map((d) => ({
                    id: d.id,
                    label: d.name,
                  }))}
                />
                {datasets.isError ? (
                  <p role="alert" className={fieldHint}>
                    Could not load datasets.{' '}
                    <button
                      className="underline"
                      onClick={() => void datasets.refetch()}
                    >
                      Retry
                    </button>
                  </p>
                ) : (
                  <p className={fieldHint}>
                    Only active examples with a linked trace can be reviewed
                    here. To grade a model’s answers, choose an eval run.
                  </p>
                )}
              </EvaluationField>
            )}
            {tab === 'traces' && (
              <>
                <div className="grid grid-cols-2 gap-3">
                  <EvaluationField label="Time range">
                    <Picker
                      className="w-full"
                      value={hours}
                      onChange={setHours}
                      placeholder="Time range"
                      options={[
                        { id: '1', label: 'Last hour' },
                        { id: '24', label: 'Last 24 hours' },
                        { id: '168', label: 'Last 7 days' },
                        { id: '720', label: 'Last 30 days' },
                      ]}
                    />
                  </EvaluationField>
                  <EvaluationField label="Status">
                    <Picker
                      className="w-full"
                      value={status}
                      onChange={setStatus}
                      placeholder="Trace status"
                      options={[
                        { id: 'all', label: 'Any status' },
                        { id: 'OK', label: 'OK' },
                        { id: 'ERROR', label: 'Error' },
                      ]}
                    />
                  </EvaluationField>
                </div>
                <EvaluationField label="Model" htmlFor="review-model">
                  <Input
                    id="review-model"
                    className={fieldClass}
                    value={model}
                    onChange={(e) => setModel(e.target.value)}
                    placeholder="All models"
                  />
                </EvaluationField>
                <EvaluationField label="Provider" htmlFor="review-provider">
                  <Input
                    id="review-provider"
                    className={fieldClass}
                    value={provider}
                    onChange={(e) => setProvider(e.target.value)}
                    placeholder="All providers"
                  />
                </EvaluationField>
              </>
            )}
          </div>
          <EvaluationField
            label={
              tab === 'traces' ? 'Recent traces to check' : 'Maximum responses'
            }
            htmlFor="review-limit"
          >
            <Input
              id="review-limit"
              className={fieldClass}
              type="number"
              min={1}
              max={1000}
              value={limit}
              onChange={(e) => setLimit(e.target.value)}
              aria-invalid={!valid}
            />
            <p className={fieldHint}>
              {valid
                ? 'Responses already in this queue are skipped.'
                : 'Enter a whole number from 1 to 1,000.'}
            </p>
          </EvaluationField>
        </SheetBody>
        <SheetFooter className={evaluationSheetFooterClass}>
          <button className={QUIET_BUTTON} onClick={() => setOpen(false)}>
            Cancel
          </button>
          <PrimaryAction
            label="Add to review"
            onClick={() => void add()}
            disabled={disabled}
          >
            {busy ? 'Adding…' : 'Add to review'}
          </PrimaryAction>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
