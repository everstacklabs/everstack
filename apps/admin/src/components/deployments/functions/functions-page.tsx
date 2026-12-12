/**
 * The Functions page: the list is the workbench. Each row is a function's
 * signature with what it does, which agents can call it and its last runs;
 * it opens in place to read, edit and try it. New function opens the same
 * bench at the top. When something is failing, one line above the list
 * says so, and failing functions sort first.
 */
import { useEffect, useMemo, useState } from 'react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { toast } from '@everstack/ui/components'
import { SkelLine } from '@everstack/ui/rows'
import { RUNS_PER_FUNCTION, useDeleteFunction, useFunctions, useFunctionsRuns, useIsolationStatus, useUpdateFunction } from '@/hooks/deployments/use-functions'
import { useAgents } from '@/hooks/deployments/use-agents'
import { usePermissions } from '@/hooks/auth'
import type { AgentDefinition } from '@/server/agents'
import type { Function } from '@/server/functions'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PrimaryAction, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { FunctionBench } from './function-bench'
import { FunctionCreate } from './function-create'
import { agentsThatCall, failingSummary, joinNames, runState, sortFailingFirst, type FunctionKind, type RunState, type TryValues } from './function-model'
import { FunctionRow, ROW_GRID } from './function-row'
import type { TryOutcome } from './try-it'

const {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  Button,
} = ui

type Handoff = { values: TryValues; outcome?: TryOutcome }

function ListHead() {
  return (
    <div className={cn('hidden border-b border-[var(--es-edge)] px-4 py-2 text-xs text-brand-main-400 md:grid', ROW_GRID)}>
      <span>Function</span>
      <span>What it does</span>
      <span>Agents that can call it</span>
      <span>Last {RUNS_PER_FUNCTION} runs</span>
      <span className="w-[10.5rem]" />
    </div>
  )
}

function LoadingRows() {
  const widths = [
    ['w-64', 'w-48', 'w-48', 'w-30'],
    ['w-72', 'w-56', 'w-40', 'w-24'],
    ['w-60', 'w-40', 'w-52', 'w-30'],
    ['w-52', 'w-44', 'w-30', 'w-16'],
    ['w-64', 'w-50', 'w-46', 'w-28'],
  ]
  return (
    <div role="status" aria-label="Loading functions">
      {widths.map((w, i) => (
        <div key={i} className={cn('border-b border-[var(--es-edge)] px-4 py-3.5', ROW_GRID)}>
          <div className="space-y-2">
            <SkelLine className={cn('max-w-full', w[0])} />
            <SkelLine className={cn('h-2 max-w-full', w[1])} />
          </div>
          <SkelLine className={cn('hidden max-w-full md:block', w[1])} />
          <SkelLine className={cn('hidden max-w-full md:block', w[3])} />
          <SkelLine className="hidden w-36 md:block" />
          <span className="hidden w-[10.5rem] md:block" />
        </div>
      ))}
    </div>
  )
}

function FirstUse({ onStart, codeAvailable }: { onStart?: (kind: FunctionKind) => void; codeAvailable: boolean }) {
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="px-4 pt-8 pb-5">
        <h2 className="text-lg font-medium text-brand-main-50">Give your agents something to call</h2>
        <p className="mt-1.5 max-w-xl text-[13px] leading-5 text-brand-main-200">
          A function is one action an agent can take: look something up, change something in one of your systems, or work on some
          data. You write it once, run it here to see what comes back, then give it to the agents that need it.
        </p>
        {onStart && <p className="mt-6 text-xs text-brand-main-400">Start from one of these</p>}
      </div>
      {onStart && (
        <div className="border-t border-[var(--es-edge)]">
          <div className="grid items-center gap-x-6 gap-y-1 border-b border-[var(--es-edge)] px-4 py-3 md:grid-cols-[minmax(0,22rem)_minmax(0,1fr)_auto]">
            <span className="flex items-center gap-3 text-[13px] font-medium text-brand-main-50">
              <Iconify.Icon icon="lucide:link" className="size-4 text-brand-main-400" />
              Call a URL you already have
            </span>
            <span className="text-xs text-brand-main-300">The function sends the agent's inputs to your endpoint and hands back the reply. Most teams start here.</span>
            <Button size="xs" variant="outline" className="justify-self-start px-2 md:justify-self-end" onClick={() => onStart('url')}>
              Start
            </Button>
          </div>
          <div className="grid items-center gap-x-6 gap-y-1 border-b border-[var(--es-edge)] px-4 py-3 md:grid-cols-[minmax(0,22rem)_minmax(0,1fr)_auto]">
            <span className="flex items-center gap-3 text-[13px] font-medium text-brand-main-50">
              <Iconify.Icon icon="lucide:code" className="size-4 text-brand-main-400" />
              Run a few lines of code
            </span>
            {codeAvailable ? (
              <span className="text-xs text-brand-main-300">Python, Node or Deno in a sandbox, with the network rule you choose.</span>
            ) : (
              <span className="text-xs text-brand-main-300">
                <span className="text-[var(--es-warn)]">Not available yet.</span> Code runs in a sandbox, and this instance has no sandbox backend set up.
              </span>
            )}
            {codeAvailable ? (
              <Button size="xs" variant="outline" className="justify-self-start px-2 md:justify-self-end" onClick={() => onStart('code')}>
                Start
              </Button>
            ) : (
              <a
                href="https://docs.everstack.ai/getting-started/functions/execution-modes/"
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1 justify-self-start text-xs text-brand-main-200 hover:text-brand-main-50 md:justify-self-end"
              >
                How to turn it on
                <Iconify.Icon icon="lucide:arrow-up-right" className="size-3.5" />
              </a>
            )}
          </div>
        </div>
      )}
      <div className="mt-auto border-t border-[var(--es-edge)] px-4 py-3 text-xs text-brand-main-400">
        Or from a terminal: <code className="font-mono text-brand-main-200">evs functions --help</code>
      </div>
    </div>
  )
}

export function FunctionsPage({ search, onSearch }: { search: string; onSearch: (value: string) => void }) {
  const { can } = usePermissions()
  const canCreate = can('resource:create')
  // Giving a function to an agent edits that agent: the agent pages' key.
  const canEditAgents = can('resource:edit')
  const { data: functions = [], isLoading, error, refetch, isRefetching } = useFunctions()
  const { data: agents = [] } = useAgents({ includeHidden: true })
  const isolation = useIsolationStatus()
  const codeAvailable = isolation.data?.available ?? false
  const update = useUpdateFunction()
  const remove = useDeleteFunction()

  const [openId, setOpenId] = useState<string | null>(null)
  const [editingId, setEditingId] = useState<string | null>(null)
  const [creating, setCreating] = useState<FunctionKind | null>(null)
  const [handoff, setHandoff] = useState<Record<string, Handoff>>({})
  const [deleteTarget, setDeleteTarget] = useState<Function | null>(null)
  const [offTarget, setOffTarget] = useState<Function | null>(null)
  const [switchingId, setSwitchingId] = useState<string | null>(null)

  const ids = useMemo(() => functions.map((f) => f.id), [functions])
  const runs = useFunctionsRuns(ids)
  const states = useMemo(() => {
    const out = new Map<string, { state: RunState; error: boolean }>()
    functions.forEach((f, i) => out.set(f.id, { state: runState(runs.runs[i], f.enabled, RUNS_PER_FUNCTION), error: !!runs.errors[i] }))
    return out
  }, [functions, runs.runs, runs.errors])
  const holders = useMemo(() => {
    const out = new Map<string, AgentDefinition[]>()
    for (const f of functions) out.set(f.id, agentsThatCall(agents, f))
    return out
  }, [functions, agents])

  // Failing first, but the order only changes when nothing is open and all
  // histories are in, so a row never jumps away from under the pointer.
  const [order, setOrder] = useState<string[] | null>(null)
  const frozen = openId !== null || creating !== null || editingId !== null
  useEffect(() => {
    if (frozen || !runs.settled) return
    const next = sortFailingFirst(functions, (f) => states.get(f.id)?.state.failing ?? false).map((f) => f.id)
    setOrder((prev) => (prev && prev.length === next.length && prev.every((id, i) => id === next[i]) ? prev : next))
  }, [frozen, runs.settled, functions, states])

  const rows = useMemo(() => {
    const rank = new Map((order ?? []).map((id, i) => [id, i]))
    const sorted = [...functions].sort((a, b) => (rank.get(a.id) ?? -1) - (rank.get(b.id) ?? -1))
    const term = search.trim().toLowerCase()
    if (!term) return sorted
    return sorted.filter((f) => f.name.toLowerCase().includes(term) || (f.description ?? '').toLowerCase().includes(term))
  }, [functions, order, search])

  const failing = functions.filter((f) => states.get(f.id)?.state.failing)
  const summary = failingSummary(
    failing.map((f) => {
      const s = states.get(f.id)!.state
      return { name: f.name, streak: s.failStreak, fillsWindow: s.streakFillsWindow, agents: (holders.get(f.id) ?? []).map((a) => a.name) }
    }),
  )
  const callable = functions.filter((f) => (holders.get(f.id) ?? []).length > 0).length
  const totals = functions.reduce(
    (acc, f) => {
      const r = states.get(f.id)?.state.runs ?? []
      return { runs: acc.runs + r.length, failed: acc.failed + r.filter((x) => !x.success).length }
    },
    { runs: 0, failed: 0 },
  )

  const startCreate = canCreate
    ? (kind: FunctionKind = 'url') => {
        setOpenId(null)
        setEditingId(null)
        setCreating(kind)
      }
    : undefined

  const toggle = (id: string) => {
    setEditingId(null)
    setOpenId((cur) => (cur === id ? null : id))
  }

  const setEnabled = async (fn: Function, enabled: boolean) => {
    setSwitchingId(fn.id)
    try {
      await update.mutateAsync({ id: fn.id, enabled })
      toast.success(enabled ? 'Function switched on' : 'Function switched off')
    } catch {
      toast.error('Could not update the function')
    } finally {
      setSwitchingId(null)
    }
  }
  const onSwitch = (fn: Function, on: boolean) => {
    if (!on && (holders.get(fn.id) ?? []).length > 0) return setOffTarget(fn)
    void setEnabled(fn, on)
  }

  const confirmDelete = async () => {
    if (!deleteTarget) return
    try {
      await remove.mutateAsync(deleteTarget.id)
      toast.success('Function deleted')
      if (openId === deleteTarget.id) setOpenId(null)
      setDeleteTarget(null)
    } catch {
      toast.error('Could not delete the function')
    }
  }

  const deleteAgents = deleteTarget ? (holders.get(deleteTarget.id) ?? []).map((a) => a.name) : []
  const offAgents = offTarget ? (holders.get(offTarget.id) ?? []).map((a) => a.name) : []
  const showSearch = functions.length > 0 || !!search

  let body
  if (isLoading) {
    body = (
      <>
        <ListHead />
        <LoadingRows />
      </>
    )
  } else if (error) {
    body = (
      <div className="px-4 pt-8">
        <h2 className="text-lg font-medium text-brand-main-50">Could not load your functions</h2>
        <p className="mt-1.5 max-w-xl text-[13px] leading-5 text-brand-main-200">
          The request for the list failed, so there is nothing to show yet. Nothing about your functions has changed.
        </p>
        <ErrorBlock message={error.message} />
        <Button variant="outline" size="sm" className="mt-4" onClick={() => void refetch()} disabled={isRefetching}>
          <Iconify.Icon icon="lucide:refresh-cw" className={cn('size-3.5', isRefetching && 'animate-spin')} />
          Try again
        </Button>
      </div>
    )
  } else if (functions.length === 0 && !creating) {
    body = <FirstUse onStart={startCreate} codeAvailable={codeAvailable} />
  } else {
    body = (
      <>
        {summary && (
          <p className="flex items-start gap-2.5 border-b border-[var(--es-edge)] px-4 py-2.5 text-[13px] text-brand-main-200">
            <span aria-hidden="true" className="mt-[7px] size-1.5 shrink-0 rounded-full bg-[var(--es-bad)]" />
            <span {...replayMask}>
              <strong className="font-medium text-brand-main-50">{summary.lead}</strong>
              {summary.rest}
            </span>
          </p>
        )}
        <ListHead />
        {creating && (
          <FunctionCreate
            kind={creating}
            codeAvailable={codeAvailable}
            onDiscard={() => setCreating(null)}
            onCreated={(id, h) => {
              setCreating(null)
              if (h) setHandoff((m) => ({ ...m, [id]: h }))
              setOpenId(id)
            }}
          />
        )}
        {rows.length === 0 && functions.length > 0 ? (
          <ListEmpty
            icon="lucide:search-x"
            title="No functions match"
            action={
              <Button variant="outline" onClick={() => onSearch('')}>
                Show all functions
              </Button>
            }
          >
            Nothing here has those words in its name or description.
          </ListEmpty>
        ) : (
          rows.map((fn) => {
            const entry = states.get(fn.id)!
            const open = openId === fn.id
            const fnHolders = holders.get(fn.id) ?? []
            return (
              <div key={fn.id}>
                <FunctionRow
                  fn={fn}
                  state={entry.state}
                  runsError={entry.error}
                  holders={fnHolders}
                  open={open}
                  onToggle={() => toggle(fn.id)}
                  onRun={() => {
                    setEditingId(null)
                    setOpenId(fn.id)
                  }}
                  onSwitch={(on) => onSwitch(fn, on)}
                  switching={switchingId === fn.id}
                  onEdit={() => {
                    setOpenId(fn.id)
                    setEditingId(fn.id)
                  }}
                  onDelete={() => setDeleteTarget(fn)}
                />
                {open && (
                  <FunctionBench
                    fn={fn}
                    state={entry.state}
                    holders={fnHolders}
                    agents={agents}
                    canEditAgents={canEditAgents}
                    editing={editingId === fn.id}
                    onEdit={() => setEditingId(fn.id)}
                    onEditDone={() => setEditingId(null)}
                    onSwitchOff={() => onSwitch(fn, false)}
                    initial={handoff[fn.id]}
                    onOutcome={(outcome) => setHandoff((m) => ({ ...m, [fn.id]: { values: m[fn.id]?.values ?? {}, outcome } }))}
                  />
                )}
              </div>
            )
          })
        )}
        {functions.length > 0 && (
          <p className="mt-auto flex flex-wrap gap-x-4 gap-y-1 border-t border-[var(--es-edge)] px-4 py-3 text-xs text-brand-main-400">
            <span>
              {functions.length} function{functions.length === 1 ? '' : 's'}
            </span>
            <span>{callable} can be called by an agent</span>
            {totals.runs > 0 && (
              <span>
                {totals.failed} of the last {totals.runs} runs failed
              </span>
            )}
          </p>
        )}
      </>
    )
  }

  return (
    <div className="flex h-full w-full flex-col">
      <PageTabsTrailing>
        {showSearch && (
          <ToolbarSearch value={search} onChange={onSearch} placeholder="Search functions" label="Search functions" className="max-md:w-28" />
        )}
        {startCreate && <PrimaryAction label="New function" className="h-7" onClick={() => startCreate('url')} />}
      </PageTabsTrailing>

      <div className="flex min-h-0 flex-1 flex-col overflow-y-auto">{body}</div>

      <AlertDialog open={deleteTarget !== null} onOpenChange={(o) => !o && setDeleteTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete this function?</AlertDialogTitle>
            <AlertDialogDescription asChild>
              <div className="space-y-2 text-brand-main-200">
                <p>
                  <span className="font-mono text-brand-main-50" {...replayMask}>
                    {deleteTarget?.name}
                  </span>{' '}
                  and its run history go. This cannot be undone.
                </p>
                <p>
                  {deleteAgents.length === 0 ? (
                    'No agent can call it, so nothing else changes.'
                  ) : (
                    <>
                      <span {...replayMask}>{joinNames(deleteAgents)}</span> can call it today. Their calls to it will fail once it is gone.
                    </>
                  )}
                </p>
              </div>
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={remove.isPending}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              onClick={(e) => {
                e.preventDefault()
                void confirmDelete()
              }}
              disabled={remove.isPending}
              className="bg-danger-surface-strong border border-danger-border text-white light:text-danger hover:bg-danger-solid"
            >
              {remove.isPending ? 'Deleting' : 'Delete'}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={offTarget !== null} onOpenChange={(o) => !o && setOffTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Switch this function off?</AlertDialogTitle>
            <AlertDialogDescription asChild>
              <div className="space-y-2 text-brand-main-200">
                <p>
                  <span {...replayMask}>{joinNames(offAgents)}</span> can call{' '}
                  <span className="font-mono text-brand-main-50" {...replayMask}>
                    {offTarget?.name}
                  </span>
                  . While it is off, their calls are refused at once with "function is disabled".
                </p>
                <p>You can switch it back on at any time.</p>
              </div>
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (offTarget) void setEnabled(offTarget, false)
                setOffTarget(null)
              }}
            >
              Switch off
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

function ErrorBlock({ message }: { message: string }) {
  return (
    <pre className="mt-4 max-w-xl overflow-auto whitespace-pre-wrap rounded-md border border-[var(--es-edge)] px-3 py-2.5 font-mono text-xs text-brand-main-200">
      {message}
    </pre>
  )
}
