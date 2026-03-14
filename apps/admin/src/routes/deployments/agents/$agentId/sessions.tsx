import { createFileRoute } from '@tanstack/react-router'
import { useSessions } from '@/hooks/deployments/use-agents'
import { SessionsList } from '@/components/deployments/agents'

export const Route = createFileRoute('/deployments/agents/$agentId/sessions')({
    component: SessionsRoute,
})

function SessionsRoute() {
    const { agentId } = Route.useParams()
    const { data: sessions = [] } = useSessions({ agentId })

    return (
        <div className="h-full overflow-y-auto p-4">
            {sessions.length > 0 ? (
                <SessionsList sessions={sessions} />
            ) : (
                <div className="text-sm text-brand-main-200 py-8 text-center">
                    No sessions yet. Sessions are created when the agent is run via the API or chat.
                </div>
            )}
        </div>
    )
}
