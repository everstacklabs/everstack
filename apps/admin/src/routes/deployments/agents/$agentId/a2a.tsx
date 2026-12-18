import { createFileRoute } from '@tanstack/react-router'
import { useAgentDeployments } from '@/hooks/deployments/use-agent-deployments'
import { AgentA2aCard } from '@/components/deployments/agents/agent-a2a-card'

export const Route = createFileRoute('/deployments/agents/$agentId/a2a')({
    component: A2aRoute,
})

function A2aRoute() {
    const { agentId } = Route.useParams()
    const { data: deployments } = useAgentDeployments(agentId)
    // Must be an *active* deployment: the A2A/MCP runner resolves the active
    // deployment specifically, so a paused/retired one is not callable.
    const hasDeployment = deployments?.some((d) => d.status === 'active') ?? false

    // Same frame and column as the Overview tab's cards.
    return (
        <div className="h-full overflow-y-auto">
            <div className="grid gap-7 p-4 pb-10 md:p-6 lg:grid-cols-2">
                <AgentA2aCard agentId={agentId} hasDeployment={hasDeployment} />
            </div>
        </div>
    )
}
