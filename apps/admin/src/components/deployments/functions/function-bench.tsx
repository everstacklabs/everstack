/**
 * An open function, in place under its row. Left: what the model reads, the
 * inputs it can pass, what it does, who can call it and its recent runs;
 * when the last run failed, a plain reading of the error and the last
 * failed run beside the last one that worked. Right: Try it. Edit turns the
 * left side into the form; nothing opens in a sheet.
 */
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { History } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { useUpdateFunction, RUNS_PER_FUNCTION } from '@/hooks/deployments/use-functions'
import type { AgentDefinition } from '@/server/agents'
import type { Function } from '@/server/functions'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { AgentChips } from './agent-chips'
import { BENCH_LINK, BenchRow, Payload } from './function-bits'
import { SyntaxText } from './function-code'
import { draftFrom, draftProblem, draftToUpdate, type FunctionDraft } from './function-draft'
import { DraftForm } from './function-editor'
import {
  agentsThatCall,
  errorMeaning,
  joinNames,
  kindOf,
  maskHeader,
  midSentence,
  runSource,
  runTime,
  runtimeOption,
  tryFields,
  NETWORK_MODES,
  type RunState,
  type TryValues,
} from './function-model'
import { TryIt, type TryOutcome } from './try-it'
import { useFunctionAccess } from './use-function-access'

const { Button, Checkbox } = ui

function seconds(ms: number): string {
  const s = Math.round(ms / 1000)
  return `${s} second${s === 1 ? '' : 's'}`
}

/** "It does", in a sentence: the endpoint or runtime, the secret headers masked, the limits. */
function ItDoes({ fn }: { fn: Function }) {
  const [showCode, setShowCode] = useState(false)
  const kind = kindOf(fn.mode)
  if (kind === 'code') {
    const runtime = runtimeOption(fn.isolated?.runtime)
    const pkgs = fn.isolated?.packages ?? []
    const network = NETWORK_MODES.find((n) => n.value === (fn.isolated?.networkMode || 'deny'))?.label ?? 'No internet'
    const hosts = fn.isolated?.allowedHosts ?? []
    return (
      <div className="space-y-1">
        <p>
          Runs {runtime?.label ?? fn.isolated?.runtime} code{pkgs.length > 0 && <span {...replayMask}> with {pkgs.join(', ')}</span>}.
        </p>
        <p className="text-brand-main-300">
          {network}
          {fn.isolated?.networkMode === 'whitelist' && hosts.length > 0 && <span {...replayMask}>: {hosts.join(', ')}</span>}. Stops after{' '}
          {seconds(fn.timeoutMs || 30_000)}, with {fn.memoryMb || 512} MB of memory.
        </p>
        {fn.isolated?.code && (
          <div className="space-y-2">
            <button type="button" aria-expanded={showCode} onClick={() => setShowCode(!showCode)} className={BENCH_LINK}>
              {showCode ? 'Hide code' : 'View code'}
            </button>
            {showCode && (
              <Payload className="whitespace-pre text-[14px] leading-[22px]">
                <SyntaxText language={runtime?.language} text={fn.isolated.code} />
              </Payload>
            )}
          </div>
        )}
      </div>
    )
  }
  if (kind === 'api') {
    const p = fn.proxy
    const mappings = p
      ? Object.keys(p.queryMapping ?? {}).length + Object.keys(p.headerMapping ?? {}).length + Object.keys(p.bodyMapping ?? {}).length + Object.keys(p.responseMapping ?? {}).length
      : 0
    return (
      <div className="space-y-1">
        <p className="font-mono" {...replayMask}>
          <span className="mr-2 text-[11px] text-brand-main-400">{p?.method}</span>
          {p?.baseUrl}
          {p?.path}
        </p>
        <p className="text-brand-main-300">
          Wraps an API with {mappings} mapping{mappings === 1 ? '' : 's'}, set through the API or the CLI.
        </p>
      </div>
    )
  }
  const headers = Object.entries(fn.webhook?.headers ?? {})
  const timeout = fn.webhook?.timeoutMs || fn.timeoutMs || 30_000
  return (
    <div className="space-y-1">
      <p className="font-mono" {...replayMask}>
        <span className="mr-2 text-[11px] text-brand-main-400">{fn.webhook?.method}</span>
        {fn.webhook?.url}
      </p>
      <p className="text-brand-main-300">
        {headers.length > 0 && (
          <>
            Sends{' '}
            {headers.map(([k, v], i) => (
              <span key={k} {...replayMask}>
                {i > 0 ? ', ' : ''}
                <span className="font-mono text-brand-main-100">
                  {k}: {maskHeader(String(v))}
                </span>
              </span>
            ))}{' '}
            and gives up after {seconds(timeout)}.
          </>
        )}
        {headers.length === 0 && <>Gives up after {seconds(timeout)}.</>}
      </p>
    </div>
  )
}

function Inputs({ fn }: { fn: Function }) {
  const fields = tryFields(fn.parameters)
  if (fields.length === 0) return <p className="text-brand-main-400">Nothing. It takes no inputs.</p>
  return (
    <div className="grid grid-cols-[minmax(0,auto)_auto_auto_minmax(0,1fr)] gap-x-6 gap-y-1 @max-[30rem]/field:grid-cols-[minmax(0,1fr)_auto_auto]" {...replayMask}>
      {fields.map((f) => (
        <div key={f.name} className="contents">
          <span className="truncate font-mono text-brand-main-50">{f.name}</span>
          <span className="text-brand-main-300">{f.type === 'json' ? 'JSON' : f.type}</span>
          <span className="text-brand-main-400">{f.required ? 'required' : 'optional'}</span>
          <span className="truncate text-brand-main-300 @max-[30rem]/field:col-span-3 @max-[30rem]/field:-mt-1 @max-[30rem]/field:mb-1">{f.description}</span>
        </div>
      ))}
    </div>
  )
}

/** What the model is told: the description, with a note when it is too thin to choose by. */
function ModelReads({ fn }: { fn: Function }) {
  const text = (fn.description ?? '').trim()
  if (!text) return <p className="text-brand-main-400">Nothing. The model sees only the name, so say what it does and when to use it.</p>
  return (
    <div className="space-y-1">
      <p className="text-[14px] leading-6 text-brand-main-50" {...replayMask}>
        {text}
      </p>
      {text.length < 40 && <p className="text-xs text-brand-main-400">This is short. Saying when to use it helps the model call it at the right time.</p>}
    </div>
  )
}

/** Long previews are cut for reading here; Try it reads the stored run itself. */
function clip(text: string, max = 280): string {
  return text.length > max ? `${text.slice(0, max)} …` : text
}

function RunPair({ label, at, source, durationMs, input, output, bad }: { label: string; at: number; source: string; durationMs: number; input: string; output: string; bad?: boolean }) {
  return (
    <BenchRow label={label}>
      <p className="mb-1.5 text-xs text-brand-main-400">
        {runTime(at)}, {midSentence(runSource(source))}, {durationMs} ms
      </p>
      <Payload>
        <span className="text-brand-main-400">input </span>
        {clip(input) || '(none)'}
        {'\n'}
        <span className="text-brand-main-400">{bad ? 'error  ' : 'result '}</span>
        <span className={cn(bad && 'text-[var(--es-bad)]')}>{clip(output) || '(empty)'}</span>
      </Payload>
    </BenchRow>
  )
}

export function FunctionBench({
  fn,
  state,
  holders,
  agents,
  canEditAgents,
  editing,
  onEdit,
  onEditDone,
  onSwitchOff,
  initial,
  onOutcome,
}: {
  fn: Function
  state: RunState
  holders: AgentDefinition[]
  agents: AgentDefinition[]
  canEditAgents: boolean
  editing: boolean
  onEdit: () => void
  onEditDone: () => void
  onSwitchOff: () => void
  initial?: { values: TryValues; outcome?: TryOutcome }
  onOutcome?: (outcome: TryOutcome) => void
}) {
  const edit = (
    <button type="button" className={BENCH_LINK} onClick={onEdit}>
      Edit
    </button>
  )
  const meaning = state.failing && state.lastFailed ? errorMeaning(state.lastFailed) : null

  return (
    <div className="grid border-b border-[var(--es-edge)] @min-[64rem]/functions:grid-cols-[minmax(0,1fr)_minmax(0,26rem)]">
      <div className="@container/function-form min-w-0 px-4 py-2 @min-[64rem]/functions:border-r @min-[64rem]/functions:border-[var(--es-edge)]">
        {editing ? (
          <FunctionEdit fn={fn} holders={holders} onDone={onEditDone} />
        ) : (
          <>
            {state.failing && state.lastFailed && (
              <>
                <BenchRow label="What this means">
                  <p className="leading-6 text-brand-main-50">
                    {meaning ?? 'The latest call failed. The error below is what the function returned.'}
                  </p>
                </BenchRow>
                <RunPair
                  label="Last failed run"
                  at={state.lastFailed.startedAtMs}
                  source={state.lastFailed.source}
                  durationMs={state.lastFailed.durationMs}
                  input={state.lastFailed.inputPreview}
                  output={state.lastFailed.errorMessage}
                  bad
                />
                {state.lastWorked && (
                  <RunPair
                    label="Last run that worked"
                    at={state.lastWorked.startedAtMs}
                    source={state.lastWorked.source}
                    durationMs={state.lastWorked.durationMs}
                    input={state.lastWorked.inputPreview}
                    output={state.lastWorked.outputPreview}
                  />
                )}
              </>
            )}
            <BenchRow label="The model reads" action={edit}>
              <ModelReads fn={fn} />
            </BenchRow>
            <BenchRow label="It can pass" action={edit}>
              <Inputs fn={fn} />
            </BenchRow>
            <BenchRow label="It does" action={edit}>
              <ItDoes fn={fn} />
            </BenchRow>
            <BenchRow label="Agents that can call it">
              <div className="space-y-2">
                <div className="flex flex-wrap items-center gap-2">
                  <AgentChips fn={fn} holders={holders} agents={agents} canEdit={canEditAgents} />
                  {state.failing && fn.enabled && (
                    <Button variant="outline" size="xs" className="h-6 px-2" onClick={onSwitchOff}>
                      Turn off until it is fixed
                    </Button>
                  )}
                </div>
                {state.failing && fn.enabled && (
                  <p className="text-xs text-brand-main-400">While it is off, calls are refused at once with "function is disabled".</p>
                )}
              </div>
            </BenchRow>
            <BenchRow label="Recent runs">
              {state.loading ? (
                <p className="text-brand-main-400">Reading runs...</p>
              ) : state.runs.length === 0 ? (
                <ListEmpty compact icon={History} title="No runs">
                  Try this function to see its result and duration.
                </ListEmpty>
              ) : (
                <div className="space-y-1">
                  <div className="grid grid-cols-[4.5rem_minmax(0,1fr)_auto_minmax(0,6rem)] gap-x-4 @max-[24rem]/field:grid-cols-[minmax(0,1fr)_auto] @max-[24rem]/field:gap-x-2 gap-y-1">
                    {state.runs.slice(0, 5).map((r) => (
                      <div key={r.id} className="contents">
                        <span className="font-mono text-xs text-brand-main-300">{runTime(r.startedAtMs)}</span>
                        <span className="truncate">{runSource(r.source)}</span>
                        <span className="text-right font-mono text-xs text-brand-main-300">{r.durationMs} ms</span>
                        <span className={cn('text-right', r.success ? 'text-brand-main-200' : 'text-[var(--es-bad)]')}>
                          {r.success ? 'Worked' : /invalid|validation/i.test(r.errorType) ? 'Bad input' : 'Failed'}
                        </span>
                      </div>
                    ))}
                  </div>
                  {state.runs.length > 5 && (
                    <p className="text-xs text-brand-main-400">
                      The ticks show the last {Math.min(state.runs.length, RUNS_PER_FUNCTION)} runs.
                    </p>
                  )}
                </div>
              )}
            </BenchRow>
          </>
        )}
      </div>
      <div className="min-w-0 border-t border-[var(--es-edge)] px-4 py-4 @min-[64rem]/functions:border-t-0">
        <TryIt key={fn.id} fn={fn} state={state} initial={initial} onOutcome={onOutcome} />
      </div>
    </div>
  )
}

/** The left side while editing: the form, a rename warning, Save and Cancel. */
function FunctionEdit({ fn, holders, onDone }: { fn: Function; holders: AgentDefinition[]; onDone: () => void }) {
  const [draft, setDraft] = useState<FunctionDraft>(() => draftFrom(fn))
  const [followRename, setFollowRename] = useState(true)
  const update = useUpdateFunction()
  const access = useFunctionAccess()
  const problem = draftProblem(draft)
  const renamed = draft.name.trim() !== fn.name
  const byName = agentsThatCall(holders, { id: '', name: fn.name })

  const save = async () => {
    if (problem) return
    try {
      await update.mutateAsync(draftToUpdate(draft, fn))
    } catch (error) {
      toast.error(error instanceof Error && error.message ? error.message : 'Could not save the function')
      return
    }
    if (renamed && followRename && byName.length > 0) {
      const results = await Promise.allSettled(byName.map((a) => access.rename(a.id, fn.name, draft.name.trim())))
      const failed = results.filter((r) => r.status === 'rejected').length
      if (failed) toast.error(`Saved, but ${failed} agent${failed === 1 ? '' : 's'} could not be updated to the new name`)
    }
    toast.success('Function saved')
    onDone()
  }

  let renameNote: ReactNode = null
  if (renamed && byName.length > 0) {
    renameNote = (
      <label className="mt-2 flex items-start gap-2 text-xs text-brand-main-200">
        <Checkbox checked={followRename} onCheckedChange={(on) => setFollowRename(on === true)} className="mt-0.5" />
        <span>
          <span {...replayMask}>{joinNames(byName.map((a) => a.name))}</span> call{byName.length === 1 ? 's' : ''} it by its old name and would lose it.
          Update {byName.length === 1 ? 'that agent' : 'those agents'} to the new name.
        </span>
      </label>
    )
  }

  return (
    <div className="pb-2">
      <DraftForm draft={draft} onChange={setDraft} creating={false} fn={fn} codeAvailable renameNote={renameNote} />
      <div className="flex flex-wrap items-center gap-3 border-t border-[var(--es-edge)] pt-3">
        <Button size="sm" onClick={save} disabled={!!problem || update.isPending}>
          {update.isPending ? 'Saving' : 'Save'}
        </Button>
        <button type="button" className={QUIET_BUTTON} onClick={onDone} disabled={update.isPending}>
          Cancel
        </button>
        {problem && <span className="text-xs text-brand-main-400">{problem}</span>}
      </div>
    </div>
  )
}
