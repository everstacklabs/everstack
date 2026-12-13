import { useState } from 'react'
import { Braces, Plus } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Button, Input, toast } from '@everstack/ui/components'
import { PlanLimitNotice } from '@/components/billing/plan-limit-notice'
import { JSONEditor } from '@/components/deployments/functions/json-editor'
import { FloatingPanelContent } from '@/components/layout/shell/floating-panel'
import { PageViews } from '@/components/layout/shell/page-views'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import {
  useCreateDataset,
  useCreateDatasetItem,
  useDatasets,
} from '@/hooks/evaluations/use-datasets'
import { useOrganizationId } from '@/hooks/evaluations/use-evaluation-org'
import { isPlanLimitError } from '@/lib/plan-limit-error'
import { replayBlock } from '@/lib/replay-privacy'
import type { JsonObject } from '@/server/datasets'
import { Check, fieldClass, fieldHint, Picker } from './definition-fields'
import {
  evaluationErrorClass,
  evaluationSheetContentClass,
  evaluationSheetSplitFooterClass,
} from './evaluation-form'
import { type Example, parseExampleField } from './examples'
import { readable } from './results'

const { Sheet, SheetBody, SheetFooter, SheetHeader, SheetTitle } = ui

export type AddToDatasetPayload = Example
type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  payload: Example | null
  sourceLabel?: string
}
type Mode = 'row' | 'scorer'
const modes = [
  { key: 'row', label: 'Dataset example' },
  { key: 'scorer', label: 'Scorer input' },
] as const

function asText(value?: JsonObject) {
  return value && Object.keys(value).length
    ? JSON.stringify(value, null, 2)
    : ''
}

function parse(text: string, field: string, required = false) {
  try {
    const value = parseExampleField(text, field, true)
    if (Object.keys(value).length) return { value }
    if (!required) return {}
    return { error: 'Add an input to save this example.' }
  } catch (e) {
    return { error: e instanceof Error ? e.message : 'Enter a JSON object.' }
  }
}

function EditableField({
  label,
  value,
  onChange,
  parsed,
  busy,
}: {
  label: string
  value: string
  onChange: (value: string) => void
  parsed: ReturnType<typeof parse>
  busy: boolean
}) {
  const [edit, setEdit] = useState(false)
  return (
    <section className="space-y-1 border-t border-[var(--es-edge)] py-2.5">
      <div className="flex items-center justify-between gap-2">
        <h3 className="text-[13px] font-medium text-brand-main-50">{label}</h3>
        <button
          type="button"
          className={QUIET_BUTTON}
          disabled={busy}
          aria-expanded={edit}
          onClick={() => setEdit(!edit)}
        >
          <Braces aria-hidden />
          {edit ? 'Preview' : 'Edit JSON'}
        </button>
      </div>
      {edit ? (
        <div className="overflow-hidden rounded-md border border-[var(--es-edge)]">
          <JSONEditor
            label={label}
            value={value}
            onChange={onChange}
            readOnly={busy}
            height="204px"
          />
        </div>
      ) : (
        <p className="max-h-48 overflow-y-auto whitespace-pre-wrap text-[13px] leading-5 text-brand-main-100 [overflow-wrap:anywhere]">
          {parsed.value
            ? readable(parsed.value) || asText(parsed.value)
            : 'None'}
        </p>
      )}
      {parsed.error && (
        <p role="alert" className="text-xs text-danger">
          {parsed.error}
        </p>
      )}
    </section>
  )
}

export function AddToDatasetDialog({
  open,
  onOpenChange,
  payload,
  sourceLabel,
}: Props) {
  const org = useOrganizationId()
  if (!open || !payload) return null
  // An active playground rerenders while other variants finish. Keep the
  // reviewed text intact for the entire time this capture is open.
  return (
    <CaptureExample
      key={org}
      initial={payload}
      source={sourceLabel}
      close={() => onOpenChange(false)}
    />
  )
}

function CaptureExample({
  initial,
  source,
  close,
}: {
  initial: Example
  source?: string
  close: () => void
}) {
  const [capture] = useState(initial)
  const {
    data: datasets = [],
    isLoading,
    error: loadError,
    refetch,
  } = useDatasets()
  const createDataset = useCreateDataset()
  const createItem = useCreateDatasetItem()
  const [mode, setMode] = useState<Mode>('row')
  const [dataset, setDataset] = useState('')
  const [createNew, setCreateNew] = useState(false)
  const [created, setCreated] = useState<{ id: string; name: string }>()
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [inputText, setInput] = useState(() => asText(capture.input))
  const [answerText, setAnswer] = useState(() => asText(capture.expectedOutput))
  const [metadataText, setMetadata] = useState(() => asText(capture.metadata))
  const [useAnswer, setUseAnswer] = useState(false)
  const [problem, setProblem] = useState<unknown>()
  const [busy, setBusy] = useState(false)
  const input = parse(inputText, 'input', true)
  const answer = parse(answerText, 'answer')
  const meta = parse(metadataText, 'metadata')
  const choices = datasets.map((d) => ({ id: d.id, label: d.name }))
  if (created && !choices.some((d) => d.id === created.id))
    choices.push({ id: created.id, label: created.name })
  const creating = createNew || (!choices.length && !isLoading && !loadError)
  const includeAnswer = mode === 'scorer' || useAnswer
  const ready =
    !busy &&
    (creating ? !!name.trim() : !!dataset) &&
    input.value &&
    !meta.error &&
    (!includeAnswer || !answer.error) &&
    (mode === 'scorer' || !useAnswer || !!answer.value)
  const submit = async () => {
    if (!ready || !input.value) return
    setProblem(undefined)
    setBusy(true)
    try {
      let target = dataset
      if (creating) {
        const result = await createDataset.mutateAsync({
          name: name.trim(),
          description: description.trim() || undefined,
        })
        target = result.dataset?.id ?? ''
        if (!target) throw new Error('The gateway did not return a dataset ID.')
        // When writing the example fails, a retry uses the dataset that
        // already exists. Do not create a duplicate or lose the edits.
        setCreated({ id: target, name: name.trim() })
        setDataset(target)
        setCreateNew(false)
      }
      await createItem.mutateAsync({
        datasetId: target,
        input:
          mode === 'row'
            ? input.value
            : {
                input: input.value,
                ...(answer.value ? { expected: answer.value } : {}),
                ...(meta.value ? { metadata: meta.value } : {}),
              },
        expectedOutput: mode === 'row' && useAnswer ? answer.value : undefined,
        metadata: mode === 'row' ? meta.value : undefined,
        sourceTraceId: capture.sourceTraceId,
        sourceObservationId: capture.sourceObservationId,
      })
      toast.success(
        creating
          ? 'Created dataset and added the example.'
          : 'Added example to dataset.',
      )
      close()
    } catch (e) {
      setProblem(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Sheet
      open
      onOpenChange={(v) => {
        if (!v && !busy) close()
      }}
    >
      <FloatingPanelContent
        side="right"
        {...replayBlock}
        className={`${evaluationSheetContentClass} sm:max-w-[520px]`}
        onKeyDown={(e) => {
          if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
            e.preventDefault()
            void submit()
          }
        }}
      >
        <SheetHeader>
          <SheetTitle>Add to dataset</SheetTitle>
        </SheetHeader>
        <SheetBody className="min-h-0 flex-1 overflow-y-auto px-4 py-3 scrollbar-macos sm:px-6">
          <PageViews<Mode>
            label="Save as"
            tabs={modes}
            value={mode}
            onChange={(v) => {
              if (!busy) setMode(v)
            }}
          />
          <ui.SheetDescription className={`${fieldHint} mt-2`}>
            {mode === 'row'
              ? `Save the input from this ${source ?? 'response'} and choose a reference answer.`
              : 'Save the input, answer and metadata together as one input for testing a scorer.'}
          </ui.SheetDescription>
          <div className="space-y-2 py-4">
            {creating ? (
              <>
                <Input
                  placeholder="Dataset name"
                  aria-label="Dataset name"
                  className={fieldClass}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  disabled={busy}
                />
                <Input
                  placeholder="Description (optional)"
                  aria-label="Description"
                  className={fieldClass}
                  value={description}
                  onChange={(e) => setDescription(e.target.value)}
                  disabled={busy}
                />
                {!!choices.length && (
                  <button
                    type="button"
                    className={QUIET_BUTTON}
                    disabled={busy}
                    onClick={() => setCreateNew(false)}
                  >
                    Choose existing dataset
                  </button>
                )}
              </>
            ) : (
              <div className="flex items-center gap-2">
                <Picker
                  value={dataset}
                  options={choices}
                  placeholder={
                    isLoading ? 'Loading datasets…' : 'Choose a dataset'
                  }
                  onChange={setDataset}
                  disabled={busy || isLoading}
                  className="min-w-0 flex-1"
                />
                <button
                  type="button"
                  className={QUIET_BUTTON}
                  disabled={busy || isLoading}
                  onClick={() => setCreateNew(true)}
                >
                  <Plus aria-hidden />
                  New dataset
                </button>
              </div>
            )}
            {loadError && (
              <div role="alert" className={evaluationErrorClass}>
                Could not load datasets.{' '}
                <button
                  type="button"
                  className="underline"
                  disabled={busy}
                  onClick={() => void refetch()}
                >
                  Try again
                </button>
              </div>
            )}
          </div>
          <EditableField
            label="Input"
            value={inputText}
            onChange={setInput}
            parsed={input}
            busy={busy}
          />
          <EditableField
            label="Captured answer"
            value={answerText}
            onChange={setAnswer}
            parsed={answer}
            busy={busy}
          />
          {mode === 'row' && (
            <div className="mb-3">
              <Check
                checked={useAnswer}
                onChange={setUseAnswer}
                disabled={busy || (!answer.value && !useAnswer)}
              >
                Use this answer as the reference
              </Check>
              <p className={fieldHint}>
                {useAnswer
                  ? 'Future runs will be compared with this answer.'
                  : 'Leave unchecked to save the question without an answer key.'}
              </p>
            </div>
          )}
          <EditableField
            label="Metadata"
            value={metadataText}
            onChange={setMetadata}
            parsed={meta}
            busy={busy}
          />
          {problem != null &&
            (isPlanLimitError(problem) ? (
              <PlanLimitNotice error={problem} />
            ) : (
              <p role="alert" className={evaluationErrorClass}>
                {problem instanceof Error
                  ? problem.message
                  : 'Could not save the example.'}
              </p>
            ))}
        </SheetBody>
        <SheetFooter className={evaluationSheetSplitFooterClass}>
          <span className="text-xs text-brand-main-400 max-sm:hidden">
            ⌘ / Ctrl + Enter
          </span>
          <div className="ml-auto flex items-center gap-2">
            <Button variant="outline" onClick={close} disabled={busy}>
              Cancel
            </Button>
            <Button onClick={() => void submit()} disabled={!ready}>
              {busy ? 'Saving…' : creating ? 'Create and add' : 'Add example'}
            </Button>
          </div>
        </SheetFooter>
      </FloatingPanelContent>
    </Sheet>
  )
}
