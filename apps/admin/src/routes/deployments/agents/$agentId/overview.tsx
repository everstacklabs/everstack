import { createFileRoute } from '@tanstack/react-router'
import { useAgent } from '@/hooks/deployments/use-agents'
import { AgentLifecycleMode } from '@/server/agents'
import { LIFECYCLE_STATUS_META } from '@/components/deployments/agents/lifecycle-status-badge'
import { formatTimestamp } from '@everstack/utils/functions/index'

export const Route = createFileRoute('/deployments/agents/$agentId/overview')({
    component: OverviewRoute,
})

function ConfigField({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
}

function OverviewRoute() {
    const { agentId } = Route.useParams()
    const { data: agent } = useAgent(agentId)

    if (!agent) return null

    const isPersistent = agent.lifecycleMode === AgentLifecycleMode.PERSISTENT

    return (
        <div className="h-full overflow-y-auto p-4 space-y-6">
            <div className="grid grid-cols-2 gap-4">
                <ConfigField label="Model" value={agent.model} mono />
                <ConfigField label="Description" value={agent.description || '-'} />
                <ConfigField label="Max Turns" value={String(agent.maxTurns)} />
                <ConfigField label="Max Tool Calls / Turn" value={String(agent.maxToolCallsPerTurn)} />
                {isPersistent && <ConfigField label="Lifecycle" value={LIFECYCLE_STATUS_META[agent.lifecycleStatus]?.label ?? 'Created'} />}
                <ConfigField label="Created" value={formatTimestamp(agent.createdAt)} />
                <ConfigField label="Updated" value={formatTimestamp(agent.updatedAt)} />
            </div>

            {agent.systemPrompt && (
                <div className="space-y-1">
                    <div className="text-[11px] text-white/45 uppercase tracking-wider">System Prompt</div>
                    <div className="rounded-md bg-brand-main-800/50 p-3 text-sm text-brand-main-100 whitespace-pre-wrap">
                        {agent.systemPrompt}
                    </div>
                </div>
            )}

            {(agent.tools?.length ?? 0) > 0 && (
                <div className="space-y-1">
                    <div className="text-[11px] text-white/45 uppercase tracking-wider">Tools ({agent.tools!.length})</div>
                    <div className="flex flex-wrap gap-2">
                        {agent.tools!.map((tool) => (
                            <span key={tool} className="px-2 py-1 rounded text-xs bg-purple-500/20 text-purple-300 font-mono">
                                {tool}
                            </span>
                        ))}
                    </div>
                </div>
            )}
        </div>
    )
}
