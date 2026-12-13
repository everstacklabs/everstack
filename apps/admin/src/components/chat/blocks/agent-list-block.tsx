import { ListEmpty } from '@/components/layout/shell/list-empty'
import { Bot } from 'lucide-react'
import { AgentCardBlock } from './agent-card-block'

interface AgentListBlockProps {
  data: Record<string, unknown>
}

export function AgentListBlock({ data }: AgentListBlockProps) {
  const agents = (data.agents as Record<string, unknown>[]) ?? []
  const total = (data.total as number) ?? agents.length

  if (agents.length === 0) {
    return (
      <ListEmpty compact icon={Bot} title="No agents found">
        Try a different name or create an agent.
      </ListEmpty>
    )
  }

  return (
    <div className="my-2 space-y-1">
      <div className="text-[11px] text-white/40 px-1 mb-1 light:text-black/40">
        {total} agent{total !== 1 ? 's' : ''}
      </div>
      {agents.map((agent) => (
        <AgentCardBlock key={agent.id as string} data={agent} />
      ))}
    </div>
  )
}
