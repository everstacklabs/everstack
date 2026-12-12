/**
 * Giving a function to an agent, taking it away, and following a rename.
 *
 * An agent's tools are one list (built-ins, MCP tools, functions), and the
 * update replaces the whole list. So each write reads the agent fresh (the
 * cached list can be 30 seconds old), changes only this function's entry,
 * and sends `{ id, tools }` alone: the update RPC leaves every field it is
 * not sent untouched (agents.go UpdateAgent), so the rest of the agent's
 * config is kept.
 */
import { useCallback, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { getAgent } from '@/server/agents'
import { useUpdateAgent } from '@/hooks/deployments/use-agents'
import { useSession } from '@/hooks/auth/use-auth'
import type { Function } from '@/server/functions'
import { renamedFunction, withFunction, withoutFunction } from './function-model'

type FnRef = Pick<Function, 'id' | 'name'>

export function useFunctionAccess() {
  const { data: session } = useSession()
  const orgId = session?.user?.organizations?.[0]?.id ?? ''
  const updateAgent = useUpdateAgent()
  const queryClient = useQueryClient()
  const [pending, setPending] = useState<Set<string>>(new Set())

  const change = useCallback(
    async (agentId: string, next: (tools: string[]) => string[]) => {
      setPending((s) => new Set(s).add(agentId))
      try {
        const fresh = (await getAgent(agentId, orgId)).agent
        if (!fresh) throw new Error('That agent no longer exists.')
        const current = [...(fresh.tools ?? [])]
        const tools = next(current)
        if (tools.length === current.length && tools.every((t, i) => t === current[i])) return
        await updateAgent.mutateAsync({ id: agentId, tools })
        await queryClient.invalidateQueries({ queryKey: ['agents'] })
      } finally {
        setPending((s) => {
          const copy = new Set(s)
          copy.delete(agentId)
          return copy
        })
      }
    },
    [orgId, updateAgent, queryClient],
  )

  return {
    pending,
    give: (agentId: string, fn: FnRef) => change(agentId, (tools) => withFunction(tools, fn)),
    takeAway: (agentId: string, fn: FnRef) => change(agentId, (tools) => withoutFunction(tools, fn)),
    rename: (agentId: string, oldName: string, newName: string) => change(agentId, (tools) => renamedFunction(tools, oldName, newName)),
  }
}
