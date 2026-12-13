/**
 * New function: the same bench as an open row, at the top of the list and
 * empty. Left is the form; right is Try it, with one field per input as you
 * define them. "Save and run" saves, then calls it once with those values;
 * "Save" only saves. Neither gives it to an agent.
 *
 * "Wrap an API" is not offered: the console has no mapping editor yet, so a
 * proxy made here would only be a URL call under another name.
 */
import { useState } from 'react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { toast } from '@everstack/ui/components'
import { useCreateFunction, useInvokeFunction } from '@/hooks/deployments/use-functions'
import { cn } from '@/lib/utils'
import type { JsonObject } from '@/server/functions'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { DraftForm } from './function-editor'
import { draftProblem, draftSchema, draftToCreate, newDraft, type FunctionDraft } from './function-draft'
import { buildInput, emptyValues, tryFields, type FunctionKind, type TryValues } from './function-model'
import { refusalMessage, TryFields, type TryOutcome } from './try-it'

const { Button } = ui

export function FunctionCreate({
  kind,
  codeAvailable,
  onDiscard,
  onCreated,
}: {
  kind: FunctionKind
  codeAvailable: boolean
  onDiscard: () => void
  /** The new function's id, and what Save and run sent and got back. */
  onCreated: (id: string, handoff?: { values: TryValues; outcome?: TryOutcome }) => void
}) {
  const [draft, setDraft] = useState<FunctionDraft>(() => newDraft(kind === 'code' && !codeAvailable ? 'url' : kind))
  const [values, setValues] = useState<TryValues>({})
  const [formError, setFormError] = useState<string | null>(null)
  const create = useCreateFunction()
  const invoke = useInvokeFunction()
  const busy = create.isPending || invoke.isPending

  const schema = draftSchema(draft)
  const fields = schema.ok ? tryFields(schema.schema) : []
  const filled = { ...emptyValues(fields), ...values }
  const problem = draftProblem(draft)

  const save = async (run: boolean) => {
    if (problem) return
    let input: JsonObject | undefined
    if (run) {
      const built = buildInput(fields, filled)
      if (!built.ok) return setFormError(built.error)
      input = built.input
    }
    setFormError(null)
    let id: string | undefined
    try {
      id = (await create.mutateAsync(draftToCreate(draft))).function?.id
    } catch (error) {
      toast.error(error instanceof Error && error.message ? error.message : 'Could not create the function')
      return
    }
    if (!id) {
      toast.error('The function was saved but did not come back. Reload to see it.')
      onDiscard()
      return
    }
    if (!run || !input) {
      toast.success('Function saved')
      onCreated(id)
      return
    }
    let outcome: TryOutcome
    try {
      outcome = { kind: 'ran', result: await invoke.mutateAsync({ id, input }) }
    } catch (error) {
      outcome = { kind: 'refused', message: refusalMessage(error) }
    }
    toast.success('Function saved')
    onCreated(id, { values: filled, outcome })
  }

  return (
    <div className="border-b border-[var(--es-edge)]">
      <div className="flex h-12 items-center justify-between border-b border-[var(--es-edge)] px-4">
        <h2 className="text-[13px] font-medium text-brand-main-50">New function</h2>
        <button type="button" className={QUIET_BUTTON} onClick={onDiscard} disabled={busy}>
          Discard
        </button>
      </div>
      <div className="grid @min-[64rem]/functions:grid-cols-[minmax(0,1fr)_minmax(0,26rem)]">
        <div className="@container/function-form min-w-0 px-4 py-2 @min-[64rem]/functions:border-r @min-[64rem]/functions:border-[var(--es-edge)]">
          <DraftForm draft={draft} onChange={setDraft} creating codeAvailable={codeAvailable} />
        </div>
        <div className="min-w-0 space-y-3 border-t border-[var(--es-edge)] px-4 py-4 @min-[64rem]/functions:border-t-0">
          <div className="flex items-center justify-between gap-3">
            <h3 className="text-[13px] font-medium text-brand-main-50">Try it</h3>
            <span className="text-xs text-brand-main-400">One field for each input you define</span>
          </div>
          <TryFields fields={fields} values={filled} onChange={setValues} disabled={busy} />
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => void save(true)}
              disabled={!!problem || busy}
              className={cn(QUIET_BUTTON, 'border border-[var(--es-edge)] text-brand-main-50')}
            >
              <Iconify.Icon icon={invoke.isPending ? 'lucide:loader-circle' : 'lucide:play'} className={cn(invoke.isPending && 'animate-spin')} />
              {invoke.isPending ? 'Running' : 'Save and run'}
            </button>
            <Button size="sm" variant="outline" onClick={() => void save(false)} disabled={!!problem || busy}>
              {create.isPending && !invoke.isPending ? 'Saving' : 'Save'}
            </Button>
          </div>
          {(formError || problem) && <p className={cn('text-xs', formError ? 'text-[var(--es-bad)]' : 'text-brand-main-400')}>{formError ?? problem}</p>}
          <p className="rounded-md bg-[var(--es-hover)] px-3 py-2.5 text-xs leading-5 text-brand-main-300">
            Saving does not give the function to any agent, so nothing calls it until you choose one. Save and run makes a real call
            {draft.kind === 'code' ? ', running the code once' : ' to the URL'}, and the run is kept in its history.
          </p>
          <div className="rounded-md border border-[var(--es-edge)] bg-[var(--es-control-bg)] px-3 py-2.5 font-mono text-xs text-brand-main-400">The result shows here.</div>
        </div>
      </div>
    </div>
  )
}
