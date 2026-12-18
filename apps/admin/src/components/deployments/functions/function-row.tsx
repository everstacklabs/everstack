import { RelativeTime } from '@everstack/admin-core'
/**
 * One function as a row: its signature the way the model sees it, what it
 * does, which agents can call it, and its last runs as ticks. The row opens
 * in place (FunctionBench) on a click or on Run; Run never calls by itself.
 */
import type { MouseEvent } from 'react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { SkelLine } from '@everstack/ui/rows'
import type { AgentDefinition } from '@/server/agents'
import type { Function } from '@/server/functions'
import { cn } from '@/lib/utils'
import { replayMask } from '@/lib/replay-privacy'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
import { RUNS_PER_FUNCTION } from '@/hooks/deployments/use-functions'
import { AgentChip } from './agent-chips'
import { RunTicks, Signature } from './function-bits'
import { kindOf, runTicks, runtimeOption, type RunState } from './function-model'

const { Switch, Button } = ui

/** The list's columns, shared by the header and every row (desktop). */
export const ROW_GRID =
  '@min-[62rem]/functions:grid @min-[62rem]/functions:grid-cols-[minmax(0,1.35fr)_minmax(0,1fr)_minmax(11.5rem,0.85fr)_minmax(0,1.05fr)_200px] @min-[62rem]/functions:items-center '

/** What the function calls: a method and URL, or the code it runs. */
export function Target({ fn, short }: { fn: Function; short?: boolean }) {
  const kind = kindOf(fn.mode)
  if (kind === 'code') {
    const runtime = runtimeOption(fn.isolated?.runtime)?.label ?? fn.isolated?.runtime ?? 'code'
    const pkgs = fn.isolated?.packages ?? []
    return (
      <span className="min-w-0 truncate text-[13px] text-brand-main-100">
        Runs {runtime}
        {!short && pkgs.length > 0 && (
          <span className="text-brand-main-400" {...replayMask}>
            {' '}
            with {pkgs.slice(0, 2).join(', ')}
            {pkgs.length > 2 ? ` and ${pkgs.length - 2} more` : ''}
          </span>
        )}
      </span>
    )
  }
  const method = kind === 'url' ? fn.webhook?.method : fn.proxy?.method
  const url = kind === 'url' ? (fn.webhook?.url ?? '') : `${fn.proxy?.baseUrl ?? ''}${fn.proxy?.path ?? ''}`
  let shown = url.replace(/^https?:\/\//, '')
  if (short) {
    try {
      shown = new URL(url).host
    } catch {
      // keep the full text
    }
  }
  return (
    <span className="flex min-w-0 items-baseline gap-1.5 font-mono">
      <span className="shrink-0 text-[11px] text-brand-main-400">{method}</span>
      <span className="truncate text-[13px] text-brand-main-100" {...replayMask}>
        {shown}
      </span>
    </span>
  )
}

/** The run column's words: when it last ran, or that it is failing, off or new. */
function RunWords({ fn, state, error }: { fn: Function; state: RunState; error: boolean }) {
  if (!fn.enabled) return <span className="text-brand-main-400">Off, calls are refused</span>
  if (error) return <span className="text-brand-main-400">Runs could not be read</span>
  if (state.failing) {
    return (
      <span className="text-[var(--es-bad)]">
        {state.streakFillsWindow ? `Failing, all last ${state.failStreak} runs` : <>Failing since <RelativeTime value={state.failingSinceMs} /></>}
      </span>
    )
  }
  if (!state.lastRun) return <span className="text-brand-main-400">Not run yet</span>
  const n = state.runs.length
  return (
    <span className="text-brand-main-400">
      {n < RUNS_PER_FUNCTION ? `${n} run${n === 1 ? '' : 's'} · ` : 'Last run '}
      <RelativeTime value={state.lastRun.startedAtMs} />
    </span>
  )
}

export function FunctionRow({
  fn,
  state,
  runsError,
  holders,
  open,
  onToggle,
  onRun,
  onSwitch,
  switching,
  onEdit,
  onDelete,
}: {
  fn: Function
  state: RunState
  runsError: boolean
  holders: AgentDefinition[]
  open: boolean
  onToggle: () => void
  onRun: () => void
  onSwitch: (on: boolean) => void
  switching: boolean
  onEdit: () => void
  onDelete: () => void
}) {
  const off = !fn.enabled
  const ticks = runTicks(state.runs, RUNS_PER_FUNCTION)
  const firstLine = state.failing && state.lastFailed ? state.lastFailed.errorMessage.split('\n')[0] : ''

  const rowClick = (e: MouseEvent<HTMLDivElement>) => {
    if ((e.target as HTMLElement).closest('[data-row-actions], button, a, input')) return
    onToggle()
  }

  const controls = (
    <div data-row-actions className="flex shrink-0 items-center gap-2">
      <Button
        variant="outline"
        type="button"
        onClick={onRun}
        disabled={off}
        className="h-7 gap-1.5 px-2.5 text-xs @max-[62rem]/functions:hidden"
      >
        <Iconify.Icon icon="lucide:play" />
        Run
      </Button>
      <Switch aria-label="Enabled" checked={fn.enabled} disabled={switching} onCheckedChange={onSwitch} />
      <RowMenu label="Function actions">
        <RowMenuItem icon="lucide:play" label="Try it" onSelect={onRun} />
        <RowMenuItem icon="lucide:square-pen" label="Edit" onSelect={onEdit} />
        <RowMenuItem icon="lucide:trash-2" label="Delete" danger onSelect={onDelete} />
      </RowMenu>
    </div>
  )

  return (
    <div
      onClick={rowClick}
      className={cn(
        'cursor-pointer border-b border-[var(--es-edge)] min-h-[49px] py-1.5 transition-colors hover:bg-[var(--es-hover)] [&>div]:px-4',
        ROW_GRID,
        open && 'bg-[var(--es-hover)]',
      )}
    >
      {/* Function: signature, then the failing error or the description */}
      <div className="min-w-0">
        <div className="flex items-center gap-3">
          <button
            type="button"
            aria-expanded={open}
            onClick={onToggle}
            className="min-w-0 flex-1 rounded text-left outline-none focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
          >
            <Signature fn={fn} muted={off} className="block @max-[62rem]/functions:whitespace-normal @max-[62rem]/functions:wrap-anywhere" />
          </button>
          <div className="@min-[62rem]/functions:hidden">{controls}</div>
        </div>
        {firstLine ? (
          <p className="text-xs text-brand-main-400 wrap-anywhere @min-[62rem]/functions:line-clamp-2">
            <span className="text-[var(--es-bad)]" {...replayMask}>
              {firstLine}
            </span>
            {state.lastWorked && <> · last worked <RelativeTime value={state.lastWorked.startedAtMs} /></>}
          </p>
        ) : (
          <p className="text-xs text-brand-main-400 wrap-anywhere @min-[62rem]/functions:line-clamp-2" {...replayMask}>
            {fn.description || 'No description yet'}
          </p>
        )}
        {/* Phone: the other columns as one line */}
        <p className="mt-1 flex min-w-0 flex-wrap items-center gap-x-1.5 text-xs text-brand-main-400 @min-[62rem]/functions:hidden">
          {state.loading ? <SkelLine className="w-20" /> : <RunWords fn={fn} state={state} error={runsError} />}
          <span aria-hidden="true">·</span>
          <Target fn={fn} short />
          <span aria-hidden="true">·</span>
          <span>{holders.length === 0 ? 'No agent yet' : `${holders.length} agent${holders.length === 1 ? '' : 's'}`}</span>
        </p>
      </div>

      <div className="hidden min-w-0 @min-[62rem]/functions:block">
        <Target fn={fn} />
      </div>

      <div className="hidden min-w-0 items-center gap-1.5 @min-[62rem]/functions:flex">
        {holders.length === 0 ? (
          <span className="text-[13px] text-brand-main-400">No agent yet</span>
        ) : (
          <>
            <AgentChip name={holders[0].name} />
            {holders.length > 1 && <span className="text-xs text-brand-main-400">+{holders.length - 1}</span>}
          </>
        )}
      </div>

      <div className="hidden min-w-0 items-center gap-3 text-[13px] @min-[62rem]/functions:flex">
        {state.loading ? (
          <>
            <RunTicks ticks={ticks} />
            <SkelLine className="w-20" />
          </>
        ) : (
          <>
            <RunTicks ticks={ticks} />
            <span className="truncate">
              <RunWords fn={fn} state={state} error={runsError} />
            </span>
          </>
        )}
      </div>

      <div className="hidden justify-end @min-[62rem]/functions:flex">{controls}</div>
    </div>
  )
}
