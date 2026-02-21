import { createFileRoute, Link } from '@tanstack/react-router'
import { useAgent, useSessions } from '@/hooks/deployments/use-agents'
import { SessionsList } from '@/components/deployments/agents'
import { AgentMemoryTab } from '@/components/deployments/agents/agent-memory-tab'
import { AgentDeploymentsTab } from '@/components/deployments/agents/agent-deployments-tab'
import { AgentTriggersTab } from '@/components/deployments/agents/agent-triggers-tab'
import { Loader } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { formatTimestamp } from '@everstack/utils/functions/index'

const { Tabs, TabsList, TabsTrigger, TabsContent } = ui

export const Route = createFileRoute('/deployments/agents/$agentId')({
    component: AgentDetailPage,
})

function AgentDetailPage() {
    const { agentId } = Route.useParams()
    const { data: agent, isLoading, error } = useAgent(agentId)
    const { data: sessions = [] } = useSessions({ agentId })

    if (isLoading) {
        return (
            <div className="flex-1 flex items-center justify-center text-white/70">
                <Loader loaderText="Loading agent..." />
            </div>
        )
    }

    if (error || !agent) {
        return (
            <div className="flex-1 flex flex-col items-center justify-center gap-4">
                <div className="text-red-400">{error?.message ?? 'Agent not found'}</div>
                <Link to="/deployments/agents" className="text-sm text-brand-secondary-400 hover:text-brand-secondary-300">
                    Back to agents
                </Link>
            </div>
        )
    }

}

function ConfigField({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
}
