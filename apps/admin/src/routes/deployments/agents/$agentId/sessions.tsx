import { ListError } from '@/components/layout/shell/list-error'
import { createFileRoute } from '@tanstack/react-router'
import { SkelRows } from '@everstack/ui/rows'
import { useSessions } from '@/hooks/deployments/use-agents'
import { SessionsList } from '@/components/deployments/agents'

export const Route = createFileRoute('/deployments/agents/$agentId/sessions')({
    component: SessionsRoute,
})

function SessionsRoute() {
    const { agentId } = Route.useParams()
    const { data: sessions = [], isLoading, error, refetch } = useSessions({ agentId })

    if (isLoading) {
        return <SkelRows count={5} label="Loading sessions" lead="dot" lines={1} meta trail="icon" flush className="es-rule-b" />
    }
    if (error) {
        return (
            <ListError title="Couldn't load sessions" error={error} onRetry={refetch} />
        )
    }
    return (
        <div className="flex h-full min-h-0 flex-col">
            <SessionsList sessions={sessions} />
        </div>
    )
}
