import { createFileRoute } from '@tanstack/react-router'
import { AgentTriggersTab } from '@/components/deployments/agents/agent-triggers-tab'

export const Route = createFileRoute('/deployments/agents/$agentId/triggers')({
    component: TriggersRoute,
})

function TriggersRoute() {
    const { agentId } = Route.useParams()

    return (
        <div className="h-full overflow-y-auto p-4">
            <AgentTriggersTab agentId={agentId} />
        </div>
    )
}
