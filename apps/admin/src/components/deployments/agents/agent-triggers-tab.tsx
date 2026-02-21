import { useState } from 'react'
import { useAgentTriggers, useDeleteTrigger, useUpdateTrigger, useTestTrigger } from '@/hooks/deployments/use-agent-triggers'
import { CreateTriggerDialog } from './create-trigger-dialog'
import { TriggerDetailSheet } from './trigger-detail-sheet'
import { ui } from '@everstack/ui'
import { formatTimestamp } from '@everstack/utils/functions/index'
import type { AgentTrigger } from '@/server/agent-triggers'

const { Button, Badge } = ui

const TRIGGER_TYPE_ICONS: Record<string, string> = {
    cron: '\u23F0',
    webhook: '\u{1F310}',
    event: '\u26A1',
}

const TRIGGER_TYPE_LABELS: Record<string, string> = {
    cron: 'Cron',
    webhook: 'Webhook',
    event: 'Event',
}

const CIRCUIT_STATE_COLORS: Record<string, string> = {
    closed: 'bg-green-500/20 text-green-300',
    open: 'bg-red-500/20 text-red-300',
    half_open: 'bg-yellow-500/20 text-yellow-300',
}

export function AgentTriggersTab({ agentId }: { agentId: string }) {
    const { data: triggers = [], isLoading } = useAgentTriggers(agentId)
    const [createOpen, setCreateOpen] = useState(false)
    const [selectedTrigger, setSelectedTrigger] = useState<AgentTrigger | null>(null)
    const deleteTrigger = useDeleteTrigger()
    const updateTrigger = useUpdateTrigger()
    const testTrigger = useTestTrigger()

    if (isLoading) {
        return <div className="text-sm text-white/50 py-8 text-center">Loading triggers...</div>
    }

    return (
        <div className="space-y-4">
            <div className="flex items-center justify-between">
                <div className="text-[11px] text-white/45 uppercase tracking-wider">
                    Triggers ({triggers.length})
                </div>
                <Button
                    size="sm"
                    variant="outline"
                    onClick={() => setCreateOpen(true)}
                    className="text-xs"
                >
                    + New Trigger
                </Button>
            </div>

            {triggers.length === 0 ? (
                <div className="text-sm text-brand-main-200 py-8 text-center">
                    No triggers configured. Create a cron schedule, webhook, or event-driven trigger to make this agent proactive.
                </div>
            ) : (
                <div className="space-y-2">
                    {triggers.map((t) => (
                        <div
                            key={t.id}
                            className="flex items-center justify-between rounded-md bg-brand-main-800/50 border border-brand-main-600 p-3 cursor-pointer hover:border-brand-secondary-500/30 transition-colors"
                            onClick={() => setSelectedTrigger(t)}
                        >
                            <div className="flex items-center gap-3 min-w-0">
                                <span className="text-lg" title={TRIGGER_TYPE_LABELS[t.triggerType] ?? t.triggerType}>
                                    {TRIGGER_TYPE_ICONS[t.triggerType] ?? '\u2699'}
                                </span>
                                <div className="min-w-0">
                                    <div className="text-sm font-medium text-brand-secondary-100 truncate">
                                        {t.name}
                                    </div>
                                    <div className="text-[11px] text-white/40 flex items-center gap-2">
                                        <span className="uppercase">{t.triggerType}</span>
                                        {t.triggerType === 'cron' && t.cronExpression && (
                                            <span className="font-mono">{t.cronExpression}</span>
                                        )}
                                        {t.triggerType === 'webhook' && t.webhookPath && (
                                            <span className="font-mono">/{t.webhookPath}</span>
                                        )}
                                        {t.triggerType === 'event' && t.eventType && (
                                            <span>{t.eventType}</span>
                                        )}
                                    </div>
                                </div>
                            </div>
                            <div className="flex items-center gap-2 shrink-0">
                                {t.circuitState && t.circuitState !== 'closed' && (
                                    <span className={`px-1.5 py-0.5 rounded text-[10px] font-medium ${CIRCUIT_STATE_COLORS[t.circuitState] ?? ''}`}>
                                        {t.circuitState}
                                    </span>
                                )}
                                <span className={`px-1.5 py-0.5 rounded text-[10px] font-medium ${t.enabled ? 'bg-green-500/20 text-green-300' : 'bg-gray-500/20 text-gray-400'}`}>
                                    {t.enabled ? 'Active' : 'Disabled'}
                                </span>
                                <Button
                                    size="sm"
                                    variant="ghost"
                                    className="text-xs h-6 px-2"
                                    onClick={(e) => {
                                        e.stopPropagation()
                                        updateTrigger.mutate({ id: t.id, enabled: !t.enabled })
                                    }}
                                >
                                    {t.enabled ? 'Disable' : 'Enable'}
                                </Button>
                                <Button
                                    size="sm"
                                    variant="ghost"
                                    className="text-xs h-6 px-2"
                                    onClick={(e) => {
                                        e.stopPropagation()
                                        testTrigger.mutate(t.id)
                                    }}
                                >
                                    Test
                                </Button>
                            </div>
                        </div>
                    ))}
                </div>
            )}

            <CreateTriggerDialog
                agentId={agentId}
                open={createOpen}
                onOpenChange={setCreateOpen}
            />

            {selectedTrigger && (
                <TriggerDetailSheet
                    trigger={selectedTrigger}
                    open={!!selectedTrigger}
                    onOpenChange={(open) => !open && setSelectedTrigger(null)}
                    onDelete={() => {
                        deleteTrigger.mutate(selectedTrigger.id)
                        setSelectedTrigger(null)
                    }}
                />
            )}
        </div>
    )
}
