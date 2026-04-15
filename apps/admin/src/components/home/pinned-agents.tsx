import { useNavigate } from '@tanstack/react-router'
import { useAgents } from '@/hooks/deployments/use-agents'
import { Bot, MessageSquare } from 'lucide-react'
import type { AgentDefinition } from '@everstack/proto/everstack/agents/v1/agents_pb'

export function PinnedAgents() {
  const navigate = useNavigate()
  const { data: agents, isLoading } = useAgents({ enabled: true, limit: 10 })

  if (isLoading) {
    return (
      <div className="space-y-2">
        <h3 className="text-xs font-medium uppercase tracking-wider text-white/40">
          Agents
        </h3>
        <div className="grid grid-cols-2 gap-2">
          {[1, 2].map((i) => (
            <div
              key={i}
              className="h-16 animate-pulse rounded-lg border border-brand-main-600 bg-brand-main-800/30"
            />
          ))}
        </div>
      </div>
    )
  }

  if (!agents?.length) {
    return (
      <div className="space-y-2">
        <h3 className="text-xs font-medium uppercase tracking-wider text-white/40">
          Agents
        </h3>
        <p className="text-xs text-white/30">
          No agents yet. Create one to get started.
        </p>
      </div>
    )
  }

  return (
    <div className="space-y-2">
      <h3 className="text-xs font-medium uppercase tracking-wider text-white/40">
        Agents
      </h3>
      <div className="grid grid-cols-2 gap-2">
        {agents.map((agent) => (
          <AgentCard
            key={agent.id}
            agent={agent}
            onClick={() =>
              navigate({ to: `/deployments/agents/${agent.id}/chat` })
            }
          />
        ))}
      </div>
    </div>
  )
}

function AgentCard({
  agent,
  onClick,
}: {
  agent: AgentDefinition
  onClick: () => void
}) {
  return (
    <button
      onClick={onClick}
      className="flex items-start gap-2.5 rounded-lg border border-brand-main-600 bg-brand-main-800/40 px-3 py-2.5 text-left transition-colors hover:border-brand-main-500 hover:bg-brand-main-800/60 group"
    >
      <div className="shrink-0 rounded-md bg-brand-main-700 p-1.5 mt-0.5">
        <Bot className="size-3.5 text-brand-secondary-400" />
      </div>
      <div className="min-w-0 flex-1">
        <p className="text-sm font-medium text-white/80 group-hover:text-white truncate">
          {agent.name}
        </p>
        {agent.description && (
          <p className="text-[11px] text-white/35 truncate mt-0.5">
            {agent.description}
          </p>
        )}
      </div>
      <MessageSquare className="size-3.5 shrink-0 mt-1 text-white/20 group-hover:text-white/40" />
    </button>
  )
}
