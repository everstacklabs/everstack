import { TriangleAlert } from 'lucide-react'
import { useEffect } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { Button } from '@everstack/ui/components'
import { useSession_ } from '@/hooks/deployments/use-agents'
import { SessionTimeline } from '@/components/deployments/agents'
import {
    DownloadSessionJsonButton,
    TranscriptSkeleton,
} from '@/components/deployments/agents/session-timeline'
import { ChatTranscript } from '@/components/deployments/agents/chat-presentation'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { useAgentSessionStore } from '@/stores/agent-session-store'

export const Route = createFileRoute('/deployments/agents/sessions/$sessionId')({
    component: SessionDetailPage,
})

function SessionDetailPage() {
    const { sessionId } = Route.useParams()
    const navigate = useNavigate()
    const { data: session, isLoading, error } = useSession_(sessionId)

    // Clean up store entry when leaving the page, not on terminal status.
    // Removing the session entry while the async CQRS projection hasn't
    // finished writing turns to the read-model causes history to appear lost.
    useEffect(() => {
        return () => {
            useAgentSessionStore.getState().removeSession(sessionId)
        }
    }, [sessionId])

    if (isLoading) {
        return (
            <div className="flex h-full w-full flex-col overflow-hidden">
                <ChatTranscript>
                    <TranscriptSkeleton />
                </ChatTranscript>
            </div>
        )
    }

    if (error || !session) {
        return (
            <ListEmpty
                icon={TriangleAlert}
                title={error ? 'Could not load this session' : 'Session not found'}
                action={
                    <Button variant="outline" onClick={() => void navigate({ to: '/deployments/agents' })}>
                        Back to agents
                    </Button>
                }
            >
                {error?.message}
            </ListEmpty>
        )
    }

    return (
        <div className="flex h-full w-full flex-col">
            {/* Download JSON was a topbar action; it now sits in the page's own row. */}
            <PageToolbar>
                <span className="ml-auto" />
                <DownloadSessionJsonButton sessionId={session.id} />
            </PageToolbar>
            <div className="flex-1 overflow-hidden">
                <SessionTimeline session={session} />
            </div>
        </div>
    )
}
