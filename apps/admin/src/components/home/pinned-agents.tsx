import { ListEmpty } from '@/components/layout/shell/list-empty'
import { Bot } from 'lucide-react'
import { useMemo } from 'react'
import { Link } from '@tanstack/react-router'
import { Iconify } from '@everstack/ui/icons'
import { useAgents } from '@/hooks/deployments/use-agents'
import { useActiveDeploymentAgentIds } from '@/hooks/deployments/use-agent-deployments'
import {
  HOME_ROW,
  HomeRowsLoading,
  HomeSection,
} from './home-layout'

const SHOWN = 4

/** The agents worked on most recently, each with where it stands. */
export function PinnedAgents() {
  // Unfiltered: `enabled` is a status filter on the server, and a disabled
  // agent is still one the user may want to open.
  const { data: agents, isLoading } = useAgents()
  const deployed = useActiveDeploymentAgentIds()

  const recent = useMemo(
    () =>
      [...(agents ?? [])]
        .sort(
          (a, b) =>
            Number(b.updatedAt?.seconds ?? 0n) -
            Number(a.updatedAt?.seconds ?? 0n),
        )
        .slice(0, SHOWN),
    [agents],
  )

  return (
    <HomeSection
      title="Agents"
      action={{ label: 'View all', to: '/deployments/agents' }}
    >
      {isLoading ? (
        <HomeRowsLoading rows={SHOWN} />
      ) : recent.length === 0 ? (
        <ListEmpty compact icon={Bot} title="No agents">
          Ask the assistant to create an agent.
        </ListEmpty>
      ) : (
        recent.map((agent) => {
          const state = !agent.enabled
            ? 'Disabled'
            : deployed.has(agent.id)
              ? 'Deployed'
              : 'Not deployed'
          return (
            <Link
              key={agent.id}
              to="/deployments/agents/$agentId/chat"
              params={{ agentId: agent.id }}
              className={HOME_ROW}
            >
              <Iconify.Icon
                icon="lucide:bot"
                className="size-4 shrink-0 text-brand-main-400 group-hover:text-brand-main-300"
              />
              <span className="min-w-0 flex-1 truncate text-brand-main-50">
                {agent.name || 'Untitled agent'}
              </span>
              <span className="flex shrink-0 items-center gap-1.5 text-xs text-brand-main-400">
                <span
                  aria-hidden
                  className={
                    state === 'Deployed'
                      ? 'size-1.5 rounded-full bg-[var(--es-ok)]'
                      : 'size-1.5 rounded-full bg-brand-main-500'
                  }
                />
                {state}
              </span>
            </Link>
          )
        })
      )}
    </HomeSection>
  )
}
