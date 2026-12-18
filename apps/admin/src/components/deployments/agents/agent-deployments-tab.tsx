import { Rocket } from 'lucide-react'
import { useState } from 'react'
import { ui } from '@everstack/ui'
import { SkelRows } from '@everstack/ui/rows'
import { formatRelativeTime, formatTimestamp } from '@everstack/utils/functions/datetime'
import { useAgentDeployments } from '@/hooks/deployments/use-agent-deployments'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { StateWord } from '@/components/deployments/sandbox/status-line'
import { replayMask } from '@/lib/replay-privacy'
import { DeployAgentDialog } from './deploy-agent-dialog'
import { DeploymentDetailSheet } from './deployment-detail-sheet'

const { Button } = ui

interface AgentDeploymentsTabProps {
    agentId: string
    agentName: string
}

const DEPLOYMENT_STATE: Record<string, { label: string; tone: 'ok' | 'warn' | 'idle' }> = {
    active: { label: 'Active', tone: 'ok' },
    paused: { label: 'Paused', tone: 'warn' },
    retired: { label: 'Retired', tone: 'idle' },
}

export function AgentDeploymentsTab({ agentId, agentName }: AgentDeploymentsTabProps) {
    const { data: deployments = [], isLoading } = useAgentDeployments(agentId)
    const [showDeploySheet, setShowDeploySheet] = useState(false)
    const [selectedDeploymentId, setSelectedDeploymentId] = useState<string | null>(null)

    return (
        <div className="flex h-full flex-1 flex-col">
            {isLoading ? (
                <SkelRows count={3} label="Loading deployments" lead="dot" lines={1} meta flush className="es-rule-b" />
            ) : deployments.length === 0 ? (
                <ListEmpty
                    icon={Rocket}
                    title="No API deployments"
                    action={<Button onClick={() => setShowDeploySheet(true)}>Deploy as API</Button>}
                >
                    Deploy this agent as an API endpoint so outside clients can call it with their own auth and rate limits.
                </ListEmpty>
            ) : (
                <>
                    <div className="flex h-11 shrink-0 items-center gap-2 border-b border-[var(--es-edge)] px-4">
                        <span className="text-[13px] font-medium text-brand-main-50">Deployments</span>
                        <span className="text-[13px] tabular-nums text-brand-main-400">{deployments.length.toLocaleString()}</span>
                        <span className="flex-1" />
                        <Button size="sm" className="h-7" onClick={() => setShowDeploySheet(true)}>
                            Deploy new version
                        </Button>
                    </div>
                    <div className="min-h-0 flex-1 overflow-y-auto">
                        {deployments.map((dep) => {
                            const state = DEPLOYMENT_STATE[dep.status] ?? { label: dep.status, tone: 'idle' as const }
                            return (
                                <button
                                    key={dep.id}
                                    type="button"
                                    onClick={() => setSelectedDeploymentId(dep.id)}
                                    className="flex min-h-11 w-full items-center gap-4 border-b border-[var(--es-edge)] px-4 py-2 text-left transition-colors hover:bg-[var(--es-hover)]"
                                >
                                    <StateWord tone={state.tone} className="w-24 shrink-0 text-sm">{state.label}</StateWord>
                                    <span className="min-w-0 truncate text-sm font-medium text-brand-main-50" {...replayMask}>{dep.name}</span>
                                    <span className="shrink-0 font-mono text-xs text-brand-main-300">v{dep.version}</span>
                                    <span className="flex-1" />
                                    {dep.rateLimitRpm > 0 && (
                                        <span className="shrink-0 text-xs tabular-nums text-brand-main-300 max-md:hidden">
                                            {dep.rateLimitRpm.toLocaleString()} req/min
                                        </span>
                                    )}
                                    <span className="w-28 shrink-0 text-right text-xs text-brand-main-400" title={formatTimestamp(dep.createdAt)}>
                                        {formatRelativeTime(dep.createdAt)}
                                    </span>
                                </button>
                            )
                        })}
                    </div>
                </>
            )}

            <DeployAgentDialog
                agentId={agentId}
                agentName={agentName}
                open={showDeploySheet}
                onOpenChange={setShowDeploySheet}
            />

            {selectedDeploymentId && (
                <DeploymentDetailSheet
                    deploymentId={selectedDeploymentId}
                    open={!!selectedDeploymentId}
                    onOpenChange={(open) => !open && setSelectedDeploymentId(null)}
                />
            )}
        </div>
    )
}
