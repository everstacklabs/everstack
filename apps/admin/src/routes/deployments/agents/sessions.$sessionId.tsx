import { createFileRoute, Link } from '@tanstack/react-router'
import { useSession_ } from '@/hooks/deployments/use-agents'
import { SessionTimeline } from '@/components/deployments/agents'
import { Loader } from '@everstack/ui/components'

export const Route = createFileRoute('/deployments/agents/sessions/$sessionId')({
    component: SessionDetailPage,
})

function SessionDetailPage() {
    const { sessionId } = Route.useParams()
    const { data: session, isLoading, error } = useSession_(sessionId)

    if (isLoading) {
        return (
            <div className="flex-1 flex items-center justify-center text-white/70">
                <Loader loaderText="Loading session..." />
            </div>
        )
    }

    if (error || !session) {
        return (
            <div className="flex-1 flex flex-col items-center justify-center gap-4">
                <div className="text-red-400">{error?.message ?? 'Session not found'}</div>
                <Link to="/deployments/agents" className="text-sm text-brand-secondary-400 hover:text-brand-secondary-300">
                    Back to agents
                </Link>
            </div>
        )
    }

    return (
        <div className="flex flex-col h-full w-full">
            <div className="flex-1 overflow-hidden">
                <SessionTimeline session={session} />
            </div>
        </div>
    )
}
