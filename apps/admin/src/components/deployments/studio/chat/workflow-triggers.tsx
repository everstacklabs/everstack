import { useMemo } from 'react'
import { Icon } from '@iconify/react'
import { Link } from '@tanstack/react-router'
import { useStudioStore } from '@/stores/studio-store'
import { useWorkflowTriggers } from '@/hooks/deployments/use-agent-triggers'
import { useAgents } from '@/hooks/deployments/use-agents'
import { describeTriggerSchedule } from '../utils/trigger-summary'

const triggerIcons: Record<string, string> = {
    cron: 'lucide:clock',
    webhook: 'lucide:webhook',
    event: 'lucide:zap',
}

/** Read-only list of the triggers that run the open workflow. */
export function WorkflowTriggers() {
    const workflowId = useStudioStore((s) => s.workflowId)
    const { data: triggers = [], isLoading, error } = useWorkflowTriggers(workflowId)
    const { data: agents = [] } = useAgents()
    const agentNameById = useMemo(() => new Map(agents.map((a) => [a.id, a.name])), [agents])

    if (isLoading) {
        return (
            <div className="flex flex-col items-center justify-center py-12 text-brand-main-400">
                <Icon icon="lucide:loader-2" className="h-8 w-8 animate-spin mb-2 opacity-50" />
                <span className="text-sm">Loading triggers...</span>
            </div>
        )
    }

    if (error) {
        return (
            <div className="m-3 rounded border border-danger-border bg-danger-surface px-3 py-2 text-xs text-danger">
                Failed to load triggers: {error.message}
            </div>
        )
    }

    if (triggers.length === 0) {
        return (
            <div className="flex flex-col items-center justify-center py-12 px-6 text-center">
                <div className="relative mb-5">
                    <div className="absolute inset-0 bg-brand-secondary-500/15 rounded-full blur-lg" />
                    <div className="relative rounded-xl border border-brand-main-600 bg-brand-main-800/80 p-3">
                        <Icon icon="lucide:zap" className="size-6 text-brand-secondary-400" />
                    </div>
                </div>
                <h3 className="text-sm font-medium text-white light:text-brand-main-50 mb-1">No triggers</h3>
                <p className="text-xs text-white/40 light:text-black/40">
                    Ask an agent to schedule this workflow, or add one from an agent's Automations tab.
                </p>
            </div>
        )
    }

    return (
        <div className="flex flex-col">
            {triggers.map((t) => (
                <div
                    key={t.id}
                    className="flex items-center gap-2.5 px-3 py-2.5 border-b border-brand-main-800"
                >
                    <Icon
                        icon={triggerIcons[t.triggerType] ?? 'lucide:play'}
                        className="h-3.5 w-3.5 text-brand-main-400 flex-shrink-0"
                    />
                    <div className="flex-1 min-w-0">
                        <div className="text-xs text-brand-main-200 truncate">{t.name || describeTriggerSchedule(t)}</div>
                        <div className="flex items-center gap-1.5 text-[10px] text-brand-main-500 mt-0.5 min-w-0">
                            <span className="font-mono truncate">{describeTriggerSchedule(t)}</span>
                            <span>·</span>
                            <Link
                                to="/deployments/agents/$agentId/automations"
                                params={{ agentId: t.agentId }}
                                className="truncate hover:text-brand-main-300 transition-colors"
                                title="Owning agent"
                            >
                                {agentNameById.get(t.agentId) || t.agentId}
                            </Link>
                        </div>
                    </div>
                    <span
                        className={`flex-shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium ${t.enabled ? 'bg-success-surface-strong text-success border border-success-border' : 'bg-brand-main-500/30 text-brand-main-200'}`}
                    >
                        {t.enabled ? 'Active' : 'Disabled'}
                    </span>
                </div>
            ))}
        </div>
    )
}
