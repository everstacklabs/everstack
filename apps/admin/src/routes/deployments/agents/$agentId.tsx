import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import { useState } from 'react'
import { useAgent, useSessions, useCreateSession } from '@/hooks/deployments/use-agents'
import { AgentFormDialog, SessionsList } from '@/components/deployments/agents'
import { Loader } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { formatTimestamp } from '@everstack/utils/functions/index'
const { Button } = ui

export const Route = createFileRoute('/deployments/agents/$agentId')({
    component: AgentDetailPage,
})

function AgentDetailPage() {
    const { agentId } = Route.useParams()
    const { data: agent, isLoading, error } = useAgent(agentId)
    const { data: sessions = [] } = useSessions({ agentId })
    const createSessionMutation = useCreateSession()
    const navigate = useNavigate()
    const [editOpen, setEditOpen] = useState(false)

    const handleNewSession = () => {
        createSessionMutation.mutate(
            { agentId },
            {
                onSuccess: (response) => {
                    const newSessionId = response.session?.id
                    if (newSessionId) {
                        navigate({ to: '/deployments/agents/sessions/$sessionId', params: { sessionId: newSessionId } })
                    }
                },
            },
        )
    }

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

    return (
        <div className="flex flex-col h-full w-full">
            <div className="flex-1 overflow-y-auto p-4 space-y-6">
                {/* Header actions */}
                <div className="flex items-center justify-between">
                    <div className="flex items-center gap-3">
                        <span className="text-sm font-medium text-white">{agent.name}</span>
                        <span className={`px-1.5 py-0.5 rounded text-[10px] font-medium ${agent.enabled ? 'bg-green-500/20 text-green-300' : 'bg-gray-500/20 text-gray-400'}`}>
                            {agent.enabled ? 'Enabled' : 'Disabled'}
                        </span>
                    </div>
                    <div className="flex items-center gap-2">
                        <Button
                            size="sm"
                            onClick={handleNewSession}
                            disabled={createSessionMutation.isPending || !agent.enabled}
                        >
                            {createSessionMutation.isPending ? 'Creating...' : 'New Session'}
                        </Button>
                        <Button variant="outline" size="sm" onClick={() => setEditOpen(true)}>
                            Edit
                        </Button>
                    </div>
                </div>
                {/* Config panel */}
                <div className="grid grid-cols-2 gap-4">
                    <ConfigField label="Model" value={agent.model} mono />
                    <ConfigField label="Description" value={agent.description || '-'} />
                    <ConfigField label="Max Turns" value={String(agent.maxTurns)} />
                    <ConfigField label="Max Tool Calls / Turn" value={String(agent.maxToolCallsPerTurn)} />
                    <ConfigField label="Created" value={formatTimestamp(agent.createdAt)} />
                    <ConfigField label="Updated" value={formatTimestamp(agent.updatedAt)} />
                </div>

                {agent.systemPrompt && (
                    <div className="space-y-1">
                        <div className="text-xs text-white/40 uppercase tracking-wider">System Prompt</div>
                        <div className="rounded-md bg-brand-main-800/50 p-3 text-sm text-white/70 whitespace-pre-wrap">
                            {agent.systemPrompt}
                        </div>
                    </div>
                )}

                {agent.tools.length > 0 && (
                    <div className="space-y-1">
                        <div className="text-xs text-white/40 uppercase tracking-wider">Tools ({agent.tools.length})</div>
                        <div className="flex flex-wrap gap-2">
                            {agent.tools.map((tool) => (
                                <span key={tool} className="px-2 py-1 rounded text-xs bg-purple-500/20 text-purple-300 font-mono">
                                    {tool}
                                </span>
                            ))}
                        </div>
                    </div>
                )}

                {/* Recent sessions */}
                <div className="space-y-2">
                    <div className="text-xs text-white/40 uppercase tracking-wider">Recent Sessions ({sessions.length})</div>
                    {sessions.length > 0 ? (
                        <SessionsList sessions={sessions} />
                    ) : (
                        <div className="text-sm text-white/50 py-4 text-center">No sessions yet</div>
                    )}
                </div>
            </div>

            <AgentFormDialog
                open={editOpen}
                onOpenChange={setEditOpen}
                agent={agent}
            />
        </div>
    )
}

function ConfigField({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
    return (
        <div className="space-y-0.5">
            <div className="text-[10px] text-white/40 uppercase tracking-wider">{label}</div>
            <div className={`text-sm text-white/80 ${mono ? 'font-mono' : ''}`}>{value}</div>
        </div>
    )
}
