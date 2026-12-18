import type { AgentDefinition, AgentDeployment } from '@everstack/proto/everstack/agents/v1/agents_pb'
import type { StorageConfig } from '@/server/storage'
import { agentState } from '@/components/deployments/agents/agent-state'
import { excerpt } from './release-summary'

export const PAGE_SIZE = 8

export function agentNodes(agents: AgentDefinition[], deployments: AgentDeployment[]) {
  const live = new Set(deployments.filter((item) => item.status === 'active').map((item) => item.agentId))
  return agents.slice(0, PAGE_SIZE).filter((agent) => !agent.hidden).map((agent) => {
    const { label, tone } = agentState(agent)
    const deployed = agent.enabled && live.has(agent.id) && (label === 'On demand' || label === 'Running')
    return {
      id: agent.id, name: excerpt(agent.name) ?? 'Agent', status: deployed ? 'Live' : label,
      model: excerpt(agent.model), description: excerpt(agent.description),
      attention: tone === 'bad' ? 'Agent failed' : undefined,
    }
  })
}

export type AgentNode = ReturnType<typeof agentNodes>[number]

export function bucketNodes(configs: StorageConfig[], page: number) {
  return configs.slice(page * PAGE_SIZE, (page + 1) * PAGE_SIZE).map(({ id, bucket, enabled }) =>
    ({ id, name: bucket, enabled }))
}

export type BucketNode = ReturnType<typeof bucketNodes>[number]
