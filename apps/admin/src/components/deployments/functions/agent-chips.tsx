/**
 * "Agents that can call it": one chip per agent whose tools hold this
 * function, with Take away on each and Give to an agent for the rest. Both
 * write the agent's tool list (see use-function-access), gated by the same
 * permission as editing an agent.
 */
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { toast } from '@everstack/ui/components'
import type { AgentDefinition } from '@/server/agents'
import type { Function } from '@/server/functions'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import { useFunctionAccess } from './use-function-access'

const { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger, DropdownMenuLabel } = ui

export const CHIP =
  'inline-flex h-6 max-w-full items-center gap-1.5 rounded-md border border-[var(--es-edge)] px-1.5 text-xs text-brand-main-100 [&_svg]:size-3 [&_svg]:shrink-0 [&_svg]:text-brand-main-400'

/** A read-only agent chip, for the row. */
export function AgentChip({ name }: { name: string }) {
  return (
    <span className={CHIP}>
      <Iconify.Icon icon="lucide:bot" />
      <span className="truncate" {...replayMask}>
        {name}
      </span>
    </span>
  )
}

export function AgentChips({
  fn,
  holders,
  agents,
  canEdit,
}: {
  fn: Function
  /** Agents whose tools hold it. */
  holders: AgentDefinition[]
  /** Every agent, for Give to an agent. */
  agents: AgentDefinition[]
  canEdit: boolean
}) {
  const access = useFunctionAccess()
  const others = agents.filter((a) => !holders.some((h) => h.id === a.id))

  const take = async (agent: AgentDefinition) => {
    try {
      await access.takeAway(agent.id, fn)
      toast.success('Taken away from the agent')
    } catch {
      toast.error('Could not change the agent\'s tools')
    }
  }
  const give = async (agent: AgentDefinition) => {
    try {
      await access.give(agent.id, fn)
      toast.success('Given to the agent')
    } catch {
      toast.error('Could not change the agent\'s tools')
    }
  }

  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {holders.length === 0 && <span className="mr-1 text-[13px] text-brand-main-400">No agent can call it yet.</span>}
      {holders.map((a) => {
        const busy = access.pending.has(a.id)
        return (
          <span key={a.id} className={cn(CHIP, busy && 'opacity-50')}>
            <Iconify.Icon icon="lucide:bot" />
            <span className="truncate" {...replayMask}>
              {a.name}
            </span>
            {canEdit && (
              <button
                type="button"
                aria-label="Take away from this agent"
                disabled={busy}
                onClick={() => void take(a)}
                className="-mr-0.5 inline-grid size-4 place-items-center rounded text-brand-main-400 hover:bg-[var(--es-hover)] hover:text-brand-main-50"
              >
                <Iconify.Icon icon="lucide:x" />
              </button>
            )}
          </span>
        )
      })}
      {canEdit && others.length > 0 && (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <button type="button" className={cn(CHIP, 'border-dashed text-brand-main-300 hover:bg-[var(--es-hover)] hover:text-brand-main-50')}>
              <Iconify.Icon icon="lucide:plus" />
              Give to an agent
            </button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" sideOffset={6} className="max-h-72 min-w-48 overflow-auto p-1">
            <DropdownMenuLabel className="text-xs font-normal text-brand-main-400">Adds it to the agent's tools</DropdownMenuLabel>
            {others.map((a) => (
              <DropdownMenuItem key={a.id} disabled={access.pending.has(a.id)} onSelect={() => void give(a)} className="gap-2 text-[13px]">
                <Iconify.Icon icon="lucide:bot" className="size-3.5" />
                <span {...replayMask}>{a.name}</span>
              </DropdownMenuItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </div>
  )
}
