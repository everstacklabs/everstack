import { createFileRoute } from '@tanstack/react-router'
import { useAgentDeployments } from '@/hooks/deployments/use-agent-deployments'
import { AgentA2aCard } from '@/components/deployments/agents/agent-a2a-card'

export const Route = createFileRoute('/deployments/agents/$agentId/a2a')({
    component: A2aRoute,
})

function A2aRoute() {
    const { agentId } = Route.useParams()
    const { data: deployments } = useAgentDeployments(agentId)
    const hasDeployment = (deployments?.length ?? 0) > 0

    return (
        <div className="h-full overflow-y-auto p-4 flex flex-col gap-4">
            <AgentA2aCard agentId={agentId} hasDeployment={hasDeployment} />
        </div>
    )
}
