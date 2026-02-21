import { useTriggerExecutions, useTestTrigger, useUpdateTrigger } from '@/hooks/deployments/use-agent-triggers'
import { ui } from '@everstack/ui'
import { formatTimestamp } from '@everstack/utils/functions/index'
import type { AgentTrigger } from '@/server/agent-triggers'

const { Sheet, SheetContent, SheetHeader, SheetTitle, Button, Badge } = ui

const STATUS_COLORS: Record<string, string> = {
    completed: 'bg-green-500/20 text-green-300',
    failed: 'bg-red-500/20 text-red-300',
    running: 'bg-blue-500/20 text-blue-300',
    pending: 'bg-yellow-500/20 text-yellow-300',
    timeout: 'bg-orange-500/20 text-orange-300',
    skipped: 'bg-gray-500/20 text-gray-400',
}

type Props = {
    trigger: AgentTrigger
    open: boolean
    onOpenChange: (open: boolean) => void
    onDelete: () => void
}

export function TriggerDetailSheet({ trigger, open, onOpenChange, onDelete }: Props) {
    const { data: execData } = useTriggerExecutions(trigger.id, 20)
    const testTrigger = useTestTrigger()
    const updateTrigger = useUpdateTrigger()

    const executions = execData?.executions ?? []

    return (
        <Sheet open={open} onOpenChange={onOpenChange}>
            <SheetContent className="w-[520px] sm:w-[600px] overflow-y-auto">
                <SheetHeader>
                    <SheetTitle className="flex items-center gap-2">
                        {trigger.name}
                        <span className={`px-1.5 py-0.5 rounded text-[10px] font-medium ${trigger.enabled ? 'bg-green-500/20 text-green-300' : 'bg-gray-500/20 text-gray-400'}`}>
                            {trigger.enabled ? 'Active' : 'Disabled'}
                        </span>
                    </SheetTitle>
                </SheetHeader>

                <div className="space-y-6 mt-6">
                    {/* Configuration */}
                    <section className="space-y-3">
                        <div className="text-[11px] text-white/45 uppercase tracking-wider">Configuration</div>
                        <div className="grid grid-cols-2 gap-3">
                            <ConfigField label="Type" value={trigger.triggerType} />
                            {trigger.triggerType === 'cron' && (
                                <>
                                    <ConfigField label="Expression" value={trigger.cronExpression} mono />
                                    <ConfigField label="Timezone" value={trigger.cronTimezone || 'UTC'} />
                                </>
                            )}
                            {trigger.triggerType === 'webhook' && trigger.webhookPath && (
                                <ConfigField label="Webhook Path" value={`/v1/triggers/webhook/${trigger.webhookPath}`} mono />
                            )}
                            {trigger.triggerType === 'event' && (
                                <>
                                    <ConfigField label="Source Agent" value={trigger.eventSourceAgentId} mono />
                                    <ConfigField label="Event Type" value={trigger.eventType} />
                                </>
                            )}
                            <ConfigField label="Timeout" value={`${trigger.timeoutSeconds}s`} />
                            <ConfigField label="Max Retries" value={String(trigger.maxRetries)} />
                            <ConfigField label="Max Concurrent" value={String(trigger.maxConcurrent)} />
                            <ConfigField label="Created" value={formatTimestamp(trigger.createdAt)} />
                        </div>

                        {trigger.inputTemplate && (
                            <div className="space-y-1">
                                <div className="text-[11px] text-white/45">Input Template</div>
                                <div className="rounded-md bg-brand-main-900 p-2 text-xs font-mono text-brand-main-100 whitespace-pre-wrap">
                                    {trigger.inputTemplate}
                                </div>
                            </div>
                        )}
                    </section>

                    {/* Circuit Breaker */}
                    <section className="space-y-3">
                        <div className="text-[11px] text-white/45 uppercase tracking-wider">Circuit Breaker</div>
                        <div className="flex items-center gap-3">
                            <span className={`px-2 py-1 rounded text-xs font-medium ${
                                trigger.circuitState === 'closed' ? 'bg-green-500/20 text-green-300' :
                                trigger.circuitState === 'open' ? 'bg-red-500/20 text-red-300' :
                                'bg-yellow-500/20 text-yellow-300'
                            }`}>
                                {trigger.circuitState || 'closed'}
                            </span>
                            <span className="text-xs text-white/40">
                                {trigger.consecutiveFailures} consecutive failures
                            </span>
                            {trigger.circuitState === 'open' && (
                                <Button
                                    size="sm"
                                    variant="outline"
                                    className="text-xs h-6"
                                    onClick={() => updateTrigger.mutate({ id: trigger.id, enabled: trigger.enabled })}
                                >
                                    Reset
                                </Button>
                            )}
                        </div>
                    </section>

                    {/* Actions */}
                    <section className="flex gap-2">
                        <Button
                            size="sm"
                            variant="outline"
                            onClick={() => testTrigger.mutate(trigger.id)}
                            disabled={testTrigger.isPending}
                        >
                            {testTrigger.isPending ? 'Firing...' : 'Test Fire'}
                        </Button>
                        <Button
                            size="sm"
                            variant="outline"
                            onClick={() => updateTrigger.mutate({ id: trigger.id, enabled: !trigger.enabled })}
                        >
                            {trigger.enabled ? 'Disable' : 'Enable'}
                        </Button>
                        <Button
                            size="sm"
                            variant="destructive"
                            onClick={onDelete}
                        >
                            Delete
                        </Button>
                    </section>

                    {/* Execution History */}
                    <section className="space-y-3">
                        <div className="text-[11px] text-white/45 uppercase tracking-wider">
                            Recent Executions ({execData?.total ?? 0})
                        </div>
                        {executions.length === 0 ? (
                            <div className="text-sm text-brand-main-200 py-4 text-center">No executions yet</div>
                        ) : (
                            <div className="space-y-1.5">
                                {executions.map((exec) => (
                                    <div key={exec.id} className="flex items-center justify-between rounded bg-brand-main-900/50 p-2 text-xs">
                                        <div className="flex items-center gap-2">
                                            <span className={`px-1.5 py-0.5 rounded text-[10px] font-medium ${STATUS_COLORS[exec.status] ?? ''}`}>
                                                {exec.status}
                                            </span>
                                            <span className="text-white/50">#{exec.attempt}</span>
                                        </div>
                                        <div className="flex items-center gap-3 text-white/40">
                                            {exec.durationMs > 0 && <span>{exec.durationMs}ms</span>}
                                            <span>{formatTimestamp(exec.startedAt)}</span>
                                        </div>
                                    </div>
                                ))}
                            </div>
                        )}
                    </section>
                </div>
            </SheetContent>
        </Sheet>
    )
}

function ConfigField({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
    return (
        <div className="space-y-0.5">
            <div className="text-[11px] text-white/45">{label}</div>
            <div className={`text-sm text-brand-main-100 truncate ${mono ? 'font-mono text-xs' : ''}`}>
                {value || '-'}
            </div>
        </div>
    )
}
