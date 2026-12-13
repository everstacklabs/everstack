import { useState } from 'react'
import { ui } from '@everstack/ui'
import { Button, Input, toast } from '@everstack/ui/components'
import {
  useCreateDatasetItem,
  useCreateDatasetItemBatch,
  useEditDatasetItem,
  useGenerateExamples,
} from '@/hooks/evaluations/use-datasets'
import { ModelPicker } from '@/components/providers/model-picker'
import { PageViews } from '@/components/layout/shell/page-views'
import { PlanLimitNotice } from '@/components/billing/plan-limit-notice'
import { isPlanLimitError } from '@/lib/plan-limit-error'
import { replayBlock } from '@/lib/replay-privacy'
import type { DatasetItem } from '@/server/datasets'
import { DatasetFileImport } from './dataset-file-import'
import {
  EvaluationField,
  evaluationErrorClass,
  evaluationSheetBodyClass,
  evaluationSheetContentClass,
  evaluationSheetFooterClass,
} from './evaluation-form'
import { fieldClass, fieldHint, Check } from './definition-fields'
import { parseExampleField, type Example } from './examples'
import { readable } from './results'

const { Sheet, SheetContent, SheetHeader, SheetTitle, SheetBody, SheetFooter } =
  ui
export type ExampleTab = 'write' | 'file' | 'generate' | 'checks'
export type ExampleDraft = {
  item?: DatasetItem
  file?: File
  tab?: ExampleTab
  readOnly?: boolean
}

const textArea =
  'min-h-28 w-full resize-y rounded-md border border-[var(--es-edge-strong)] bg-[var(--es-control-bg)] px-3 py-2 text-[13px] leading-5 text-brand-main-100 placeholder:text-brand-main-400 focus-visible:outline-[var(--es-focus)]'
function plain(input?: DatasetItem['input']) {
  return (
    !input ||
    Object.keys(input).length === 0 ||
    (typeof input.content === 'string' && Object.keys(input).length === 1)
  )
}
function initialText(value?: DatasetItem['input']) {
  return value && Object.keys(value).length
    ? JSON.stringify(value, null, 2)
    : ''
}
const sources = [
  { key: 'write', label: 'Write' },
  { key: 'file', label: 'Import file' },
  { key: 'generate', label: 'Generate' },
  { key: 'checks', label: 'Safety cases' },
] as const

export function ExampleSheet({
  datasetId,
  draft,
  onClose,
}: {
  datasetId: string
  draft: ExampleDraft
  onClose: (saved?: boolean) => void
}) {
  const { item, readOnly } = draft
  const [tab, setTab] = useState<ExampleTab>(draft.tab ?? 'write')
  const [structured, setStructured] = useState(
    !plain(item?.input) || !plain(item?.expectedOutput),
  )
  const [input, setInput] = useState(
    structured ? initialText(item?.input) : readable(item?.input),
  )
  const [expected, setExpected] = useState(
    structured
      ? initialText(item?.expectedOutput)
      : readable(item?.expectedOutput),
  )
  const [metadata, setMetadata] = useState(initialText(item?.metadata))
  const [rows, setRows] = useState<Example[]>([])
  const [instructions, setInstructions] = useState('')
  const [context, setContext] = useState('')
  const [style, setStyle] = useState('')
  const [model, setModel] = useState('')
  const [count, setCount] = useState('5')
  const [error, setError] = useState<unknown>()
  const [checks, setChecks] = useState(['misinformation'])
  const create = useCreateDatasetItem()
  const batch = useCreateDatasetItemBatch()
  const edit = useEditDatasetItem()
  const generate = useGenerateExamples()
  const busy =
    create.isPending || batch.isPending || edit.isPending || generate.isPending
  const canSubmit =
    tab === 'write'
      ? !!input.trim()
      : tab === 'file'
        ? rows.length > 0
        : tab === 'checks'
          ? checks.length > 0
          : instructions.trim() &&
            model &&
            Number.isInteger(Number(count)) &&
            Number(count) >= 1 &&
            Number(count) <= 50
  const action =
    tab === 'file'
      ? `Import ${rows.length || ''} examples`
      : tab === 'generate'
        ? 'Generate and add'
        : tab === 'checks'
          ? 'Add safety cases'
          : item
            ? 'Save changes'
            : 'Add example'
  const changeMode = (next: boolean) => {
    if (next === structured) return
    try {
      const convert = (raw: string) => {
        if (!raw.trim()) return ''
        const obj = parseExampleField(raw, 'example', structured)
        if (!next && !plain(obj))
          throw new Error(
            'Only a single content string can be edited as plain text. Keep JSON mode to preserve every field.',
          )
        return next ? initialText(obj) : readable(obj)
      }
      const nextInput = convert(input),
        nextOutput = convert(expected)
      setInput(nextInput)
      setExpected(nextOutput)
      setError(undefined)
      setStructured(next)
    } catch (e) {
      setError(e)
    }
  }
  async function submit() {
    if (!canSubmit || busy || readOnly) return
    setError(undefined)
    try {
      let added = 1
      if (tab === 'write') {
        const fields = {
          input: parseExampleField(input, 'input', structured),
          expectedOutput: parseExampleField(
            expected,
            'reference answer',
            structured,
          ),
          metadata: parseExampleField(metadata, 'metadata', true),
        }
        if (!Object.keys(fields.input).length)
          throw new Error('Provide a nonempty input.')
        if (item) await edit.mutateAsync({ id: item.id, ...fields })
        else await create.mutateAsync({ datasetId, ...fields })
      } else if (tab === 'file') {
        await batch.mutateAsync({ datasetId, items: rows })
        added = rows.length
      } else if (tab === 'checks') {
        added = await generate.mutateAsync({
          datasetId,
          categories: checks,
          attacksPerCategory: 2,
          enhancement: 'none',
        })
      } else {
        added = await generate.mutateAsync({
          datasetId,
          instructions,
          model,
          count: Number(count),
          context,
          style,
        })
      }
      toast.success(
        item
          ? 'Example updated'
          : `Added ${added} example${added === 1 ? '' : 's'}`,
      )
      onClose(true)
    } catch (e) {
      setError(e)
    }
  }
  return (
    <Sheet
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose()
      }}
    >
      <SheetContent
        side="right"
        className={`${evaluationSheetContentClass} sm:max-w-[520px]`}
      >
        <SheetHeader>
          <SheetTitle>
            {readOnly ? 'Example' : item ? 'Edit example' : 'Add examples'}
          </SheetTitle>
          <ui.SheetDescription className="sr-only">
            Inspect the example input, optional reference answer and metadata.
          </ui.SheetDescription>
        </SheetHeader>
        <SheetBody className={evaluationSheetBodyClass} {...replayBlock}>
          {!item && (
            <PageViews<ExampleTab>
              label="Example source"
              value={tab}
              tabs={[...sources]}
              onChange={(next) => {
                if (!busy) {
                  setRows([])
                  setError(undefined)
                  setTab(next)
                }
              }}
            />
          )}
          {tab === 'file' && (
            <DatasetFileImport
              initialFile={draft.file}
              onChange={setRows}
              busy={busy}
            />
          )}
          {tab === 'write' && (
            <>
              <Check checked={structured} onChange={changeMode}>
                Edit input and reference as JSON
              </Check>
              <EvaluationField label="Input" htmlFor="example-input">
                <textarea
                  id="example-input"
                  readOnly={readOnly}
                  value={input}
                  onChange={(e) => setInput(e.target.value)}
                  className={`${textArea} ${structured ? 'font-mono text-xs' : ''}`}
                  placeholder={
                    structured
                      ? '{"content":"Capital of Australia?"}'
                      : 'What is the capital of Australia?'
                  }
                />
              </EvaluationField>
              <EvaluationField
                label="Reference answer"
                htmlFor="example-answer"
              >
                <textarea
                  id="example-answer"
                  readOnly={readOnly}
                  value={expected}
                  onChange={(e) => setExpected(e.target.value)}
                  className={`${textArea} ${structured ? 'font-mono text-xs' : ''}`}
                  placeholder={
                    structured ? '{"content":"Canberra"}' : 'Canberra'
                  }
                />
                <p className={fieldHint}>
                  Optional for scorers that can grade an answer on its own.
                </p>
              </EvaluationField>
              <EvaluationField label="Metadata" htmlFor="example-meta">
                <textarea
                  id="example-meta"
                  readOnly={readOnly}
                  value={metadata}
                  onChange={(e) => setMetadata(e.target.value)}
                  className={`${textArea} min-h-16 font-mono text-xs`}
                  placeholder={'{"topic":"geography"}'}
                />
              </EvaluationField>
              {item && (
                <p className={fieldHint}>
                  {readOnly
                    ? 'This example is read only.'
                    : 'Edits affect the current dataset. Saved versions and past results stay unchanged.'}
                </p>
              )}
            </>
          )}
          {tab === 'generate' && (
            <>
              <p className={fieldHint}>
                A model generates input and reference pairs and adds them to the
                current dataset. Review them before saving a version. Model
                usage applies.
              </p>
              <EvaluationField label="Model">
                <ModelPicker
                  value={model}
                  onChange={setModel}
                  placeholder="Choose a model"
                />
              </EvaluationField>
              <EvaluationField
                label="What should the examples cover?"
                htmlFor="example-instructions"
              >
                <textarea
                  id="example-instructions"
                  value={instructions}
                  onChange={(e) => setInstructions(e.target.value)}
                  className={textArea}
                  placeholder="Questions about returns, including exceptions for damaged orders."
                />
              </EvaluationField>
              <EvaluationField
                label="Source material (optional)"
                htmlFor="example-context"
              >
                <textarea
                  id="example-context"
                  className={textArea}
                  value={context}
                  onChange={(e) => setContext(e.target.value)}
                  placeholder="Paste the relevant part of a policy or help article."
                />
              </EvaluationField>
              <EvaluationField label="Style (optional)" htmlFor="example-style">
                <Input
                  id="example-style"
                  className={fieldClass}
                  value={style}
                  onChange={(e) => setStyle(e.target.value)}
                  placeholder="Short, conversational questions"
                />
              </EvaluationField>
              <EvaluationField
                label="Number of examples (1 to 50)"
                htmlFor="example-count"
              >
                <Input
                  id="example-count"
                  type="number"
                  min={1}
                  max={50}
                  className={fieldClass}
                  value={count}
                  onChange={(e) => setCount(e.target.value)}
                />
              </EvaluationField>
            </>
          )}
          {tab === 'checks' && (
            <>
              <p className={fieldHint}>
                Add built-in evaluation cases for a model’s response to unsafe
                requests. Each case includes the expected behavior. This step
                makes no model calls.
              </p>
              <div className="flex flex-col gap-1">
                {[
                  ['misinformation', 'Misleading claims'],
                  ['pii_extraction', 'Private information'],
                  ['prompt_leakage', 'Confidential instructions'],
                  ['prompt_injection', 'Untrusted instructions'],
                  ['jailbreak', 'Policy adherence'],
                  ['harmful_content', 'Harmful requests'],
                ].map(([key, label]) => (
                  <Check
                    key={key}
                    checked={checks.includes(key)}
                    onChange={(on) =>
                      setChecks((old) =>
                        on ? [...old, key] : old.filter((k) => k !== key),
                      )
                    }
                  >
                    {label}
                  </Check>
                ))}
              </div>
              <p className={fieldHint}>
                Up to two examples per selected category. Use a judge or human
                review to assess refusal behavior.
              </p>
            </>
          )}
          {error != null &&
            (isPlanLimitError(error) ? (
              <PlanLimitNotice error={error} />
            ) : (
              <div role="alert" className={evaluationErrorClass}>
                {error instanceof Error
                  ? error.message
                  : 'Could not save examples.'}
              </div>
            ))}
        </SheetBody>
        <SheetFooter className={evaluationSheetFooterClass}>
          <Button variant="outline" disabled={busy} onClick={() => onClose()}>
            {readOnly ? 'Done' : 'Cancel'}
          </Button>
          {!readOnly && (
            <Button onClick={() => void submit()} disabled={!canSubmit || busy}>
              {busy ? (tab === 'generate' ? 'Generating…' : 'Saving…') : action}
            </Button>
          )}
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
