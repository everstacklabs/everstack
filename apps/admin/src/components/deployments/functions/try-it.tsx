/**
 * Try it: one field per input, built from the function's schema, an
 * explicit Run, and the result as the agent gets it back.
 *
 * Every run is a real call (a webhook fires, code runs), so nothing here
 * runs on its own: not on open, not on review, not on refetch. Reviewing a
 * past run reads its stored input and checks it first; a cut-short or
 * mismatched input leaves the fields blank and says so.
 */
import { useEffect, useMemo, useRef, useState } from 'react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { toast } from '@everstack/ui/components'
import { ConnectError } from '@everstack/client'
import { useFunctionRun, useInvokeFunction, useIsolationStatus } from '@/hooks/deployments/use-functions'
import type { Function, InvokeResult } from '@/server/functions'
import { cn } from '@/lib/utils'
import { replayBlock, replayMask } from '@/lib/replay-privacy'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { BENCH_LINK, Payload, formatResult } from './function-bits'
import { CodeInput, SyntaxText } from './function-code'
import {
  buildInput,
  emptyValues,
  kindOf,
  reviewStoredInput,
  runTime,
  tryFields,
  type RunState,
  type TryField,
  type TryValues,
} from './function-model'

const { Input, Switch } = ui

/** `wasFailing`: the function's last run had failed before this one, so a failure reads "Still failing". */
export type TryOutcome = { kind: 'ran'; result: InvokeResult; wasFailing?: boolean } | { kind: 'refused'; message: string }

/** What a refused call says, without the transport's code prefix. */
export function refusalMessage(error: unknown): string {
  if (error instanceof ConnectError) return error.rawMessage || 'The call was refused.'
  if (error instanceof Error && error.message) return error.message
  return 'The call was refused.'
}

/** The fields alone; Try it and the create bench both draw them. */
export function TryFields({
  fields,
  values,
  onChange,
  disabled,
}: {
  fields: TryField[]
  values: TryValues
  onChange: (values: TryValues) => void
  disabled?: boolean
}) {
  if (fields.length === 0) {
    return <p className="text-xs text-brand-main-400">This function takes no inputs.</p>
  }
  const set = (name: string, value: string) => onChange({ ...values, [name]: value })
  return (
    <div className="space-y-3" {...replayMask}>
      {fields.map((f) => {
        const id = `try-${f.name}`
        return (
          <div key={f.name} className="space-y-1.5">
            <label htmlFor={id} className="block text-xs text-brand-main-400">
              <span className="font-mono text-[13px] text-brand-main-50">{f.name}</span> {f.type === 'json' ? 'JSON' : f.type}
              {f.required ? ', required' : ''}
            </label>
            {f.type === 'boolean' ? (
              <div className="flex items-center gap-2">
                <Switch id={id} checked={values[f.name] === 'true'} disabled={disabled} onCheckedChange={(on) => set(f.name, on ? 'true' : 'false')} />
                <span className="font-mono text-xs text-brand-main-200">{values[f.name] === 'true' ? 'true' : 'false'}</span>
              </div>
            ) : f.type === 'json' ? (
              // The function's own words, as the placeholder below: replay records neither.
              <div {...replayBlock}>
                <CodeInput
                  id={id}
                  language="json"
                  value={values[f.name] ?? ''}
                  disabled={disabled}
                  onChange={(value) => set(f.name, value)}
                  placeholder={f.description || 'A JSON value'}
                  rows={3}
                />
              </div>
            ) : (
              <Input
                {...replayBlock}
                id={id}
                value={values[f.name] ?? ''}
                disabled={disabled}
                inputMode={f.type === 'string' ? undefined : 'decimal'}
                onChange={(e) => set(f.name, e.target.value)}
                placeholder={f.description}
                className={cn('h-8 font-mono text-[13px]', f.type !== 'string' && 'w-32')}
              />
            )}
          </div>
        )
      })}
    </div>
  )
}

/** The result block: what came back, word for word, or why nothing ran. */
export function TryResult({ outcome }: { outcome: TryOutcome }) {
  if (outcome.kind === 'refused') {
    return (
      <div className="space-y-2">
        <p className="text-xs text-brand-main-100">
          <span className="text-[var(--es-bad)]">Not run.</span> The gateway refused the call, so nothing was sent.
        </p>
        <Payload tone="bad">{outcome.message}</Payload>
      </div>
    )
  }
  const r = outcome.result
  const { text, language } = r.success ? formatResult(r.result) : { text: r.error || 'The function failed without a message.' }
  const copy = () => {
    void navigator.clipboard?.writeText(text).then(
      () => toast.success('Copied'),
      () => toast.error('Could not copy'),
    )
  }
  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between gap-3 text-xs">
        <p className="text-brand-main-400">
          {r.success ? (
            <span className="text-brand-main-50">Worked</span>
          ) : (
            <span className="text-[var(--es-bad)]">{outcome.wasFailing ? 'Still failing.' : 'Failed.'}</span>
          )}{' '}
          in {r.durationMs} ms
        </p>
        <button type="button" onClick={copy} className={BENCH_LINK}>
          Copy
        </button>
      </div>
      <Payload tone={r.success ? undefined : 'bad'}>
        {language ? <SyntaxText text={text} language={language} /> : text}
      </Payload>
      <p className="text-xs text-brand-main-400">
        {r.success ? 'This is the result the agent gets back.' : 'The agent gets this error back as the tool result.'}
      </p>
    </div>
  )
}

type Review = { runId: string; startedAtMs: number; failed: boolean }

export function TryIt({
  fn,
  state,
  initial,
  onOutcome,
}: {
  fn: Function
  state: RunState
  /** Handed over from Save and run, so the new row opens with its first result. */
  initial?: { values: TryValues; outcome?: TryOutcome }
  onOutcome?: (outcome: TryOutcome) => void
}) {
  const fields = useMemo(() => tryFields(fn.parameters), [fn.parameters])
  const [values, setValues] = useState<TryValues>(() => initial?.values ?? emptyValues(fields))
  const [outcome, setOutcome] = useState<TryOutcome | undefined>(initial?.outcome)
  const [formError, setFormError] = useState<string | null>(null)
  const [review, setReview] = useState<Review | null>(null)
  const [notice, setNotice] = useState<{ title: string; body: string } | null>(null)
  const invoke = useInvokeFunction()
  const isolation = useIsolationStatus()
  const detail = useFunctionRun(review?.runId)
  // The run whose input has been put in the form, so a refetch does not
  // overwrite what someone has typed since.
  const applied = useRef<string | null>(null)
  const kind = kindOf(fn.mode)
  const codeUnavailable = kind === 'code' && isolation.data !== undefined && !isolation.data.available

  // A reviewed run fills the form only when its stored input is whole and
  // still fits the function; otherwise the fields are cleared and the
  // notice says why. Nothing is sent either way.
  useEffect(() => {
    if (!review || !detail.data || detail.data.id !== review.runId || applied.current === review.runId) return
    applied.current = review.runId
    const checked = reviewStoredInput(detail.data.inputPreview, fn.parameters)
    if (checked.status === 'ok') {
      setValues(checked.values)
      setNotice(null)
    } else {
      setValues(emptyValues(fields))
      setNotice(
        checked.status === 'incomplete'
          ? { title: 'Only part of the input was saved', body: 'Review the inputs and enter a complete request. Nothing has been sent.' }
          : { title: 'The saved input does not fit this function', body: `${checked.reason} Enter a new request. Nothing has been sent.` },
      )
    }
    setFormError(null)
  }, [review, detail.data, fn.parameters, fields])

  const reviewTarget = state.failing ? state.lastFailed : state.lastRun
  const startReview = () => {
    if (!reviewTarget) return
    applied.current = null
    setNotice(null)
    setReview({ runId: reviewTarget.id, startedAtMs: reviewTarget.startedAtMs, failed: !reviewTarget.success })
  }

  const run = async () => {
    const built = buildInput(fields, values)
    if (!built.ok) {
      setFormError(built.error)
      return
    }
    setFormError(null)
    let next: TryOutcome
    try {
      const wasFailing = state.failing
      next = { kind: 'ran', result: await invoke.mutateAsync({ id: fn.id, input: built.input }), wasFailing }
    } catch (error) {
      next = { kind: 'refused', message: refusalMessage(error) }
    }
    setOutcome(next)
    onOutcome?.(next)
  }

  const off = !fn.enabled
  const reviewing = review && detail.isFetching
  const liveNote = kind === 'code' ? 'Live runs run the code' : 'Live runs call the endpoint'

  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between gap-3">
        <h3 className="text-[13px] font-medium text-brand-main-50">Try it</h3>
        {reviewTarget && (
          <button type="button" onClick={startReview} disabled={!!reviewing} className={BENCH_LINK}>
            {state.failing ? 'Review the failed input' : 'Review last input'}
          </button>
        )}
      </div>

      {review && (
        <p className="text-xs text-brand-main-400">
          {reviewing
            ? 'Reading the saved input...'
            : detail.isError
              ? 'Could not read that run. Enter the input by hand.'
              : !notice
                ? `Filled from the ${review.failed ? 'failed ' : ''}run at ${runTime(review.startedAtMs)}. Check it before you run it.`
                : null}
        </p>
      )}
      {notice && (
        <div role="status" className="rounded-md bg-[var(--es-hover)] px-3 py-2.5">
          <p className="text-[13px] text-brand-main-50">{notice.title}</p>
          <p className="mt-1 text-xs text-brand-main-300">{notice.body}</p>
        </div>
      )}

      <TryFields fields={fields} values={values} onChange={setValues} disabled={invoke.isPending} />

      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <button
          type="button"
          onClick={run}
          disabled={off || codeUnavailable || invoke.isPending || !!reviewing}
          className={cn(QUIET_BUTTON, 'border border-[var(--es-edge)] text-brand-main-50')}
        >
          <Iconify.Icon icon={invoke.isPending ? 'lucide:loader-circle' : state.failing ? 'lucide:refresh-cw' : 'lucide:play'} className={cn(invoke.isPending && 'animate-spin')} />
          {invoke.isPending ? 'Running' : state.failing && review?.failed ? 'Run again' : 'Run'}
        </button>
        <span className="text-xs text-brand-main-400">
          {off ? 'Switched off, so calls are refused.' : codeUnavailable ? 'Code needs a sandbox backend, and none is set up.' : liveNote}
        </span>
      </div>
      {formError && <p className="text-xs text-[var(--es-bad)]">{formError}</p>}

      {outcome ? (
        <TryResult outcome={outcome} />
      ) : (
        <div className="rounded-md border border-[var(--es-edge)] bg-[var(--es-control-bg)] px-3 py-2.5 font-mono text-xs text-brand-main-400">The result shows here.</div>
      )}
    </div>
  )
}
