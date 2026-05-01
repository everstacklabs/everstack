import { useState } from 'react'
import { useSandboxInstances, useRecreateSandbox, useStopSandbox, useReviveSandbox, useTerminateSandbox } from '@/hooks/deployments/use-sandbox'
import { useSandboxSSHInfo } from '@/hooks/deployments/use-sandbox-ssh'
import { Loader, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import type { SandboxInstance } from '@/server/sandbox'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { useNavigate } from '@tanstack/react-router'
import { isSandboxIntermediate, isSandboxRunning, isSandboxStopped, sandboxLifecycle } from './lifecycle'

function SSHCell({ sandboxId }: { sandboxId: string }) {
    const { data: sshInfo, isLoading } = useSandboxSSHInfo(sandboxId)
    const [copied, setCopied] = useState(false)

    if (isLoading) return <span className="text-xs text-white/20">...</span>
    if (!sshInfo?.enabled) {
        return (
            <span className="text-xs text-white/30" title={sshInfo?.disabledReason || 'SSH unavailable'}>
                unavailable
            </span>
        )
    }

    const connStr = sshInfo.connectionString ?? ''
    // Extract just the user@host part for display (e.g., "calm-lark@localhost")
    const match = connStr.match(/ssh\s+(\S+@\S+)/)
    const shortLabel = match?.[1] ?? connStr

    const handleCopy = () => {
        navigator.clipboard.writeText(connStr)
        setCopied(true)
        toast.success('SSH command copied')
        setTimeout(() => setCopied(false), 2000)
    }

    return (
        <button
            onClick={handleCopy}
            className="inline-flex items-center gap-1.5 px-2 py-1 rounded text-xs font-mono bg-brand-main-700/40 text-brand-secondary-400 hover:text-brand-secondary-300 hover:bg-brand-main-700/70 transition-colors max-w-full"
            title={connStr}
        >
            <span className="truncate">{shortLabel}</span>
            <Iconify.Icon icon={copied ? 'heroicons:check' : 'heroicons:clipboard-document'} className="size-3.5 shrink-0" />
        </button>
    )
}

// All sandbox state badges live inside the brand palette. Distinction is by
// fill intensity (active states pop, terminal states fade), not by hue. We
// avoid hard-coded greens/yellows/reds to keep the surface coherent.
const STATUS_STYLES: Record<string, string> = {
    pending: 'bg-brand-secondary-400/15 text-brand-secondary-200 border-brand-secondary-400/30',
    running: 'bg-brand-secondary-400/20 text-brand-secondary-200 border-brand-secondary-400/40',
    stopped: 'bg-brand-main-600/40 text-white/55 border-brand-main-500/40',
    failed: 'bg-brand-main-600/40 text-white/70 border-brand-main-500/50',
}

const LIFECYCLE_STYLES: Record<string, string> = {
    pending: 'bg-brand-secondary-400/15 text-brand-secondary-200 border-brand-secondary-400/30',
    provisioning: 'bg-brand-secondary-400/15 text-brand-secondary-200 border-brand-secondary-400/30',
    creating: 'bg-brand-secondary-400/15 text-brand-secondary-200 border-brand-secondary-400/30',
    running: 'bg-brand-secondary-400/20 text-brand-secondary-200 border-brand-secondary-400/40',
    stopping: 'bg-brand-secondary-400/10 text-brand-secondary-300 border-brand-secondary-400/25',
    stopped: 'bg-brand-main-600/40 text-white/55 border-brand-main-500/40',
    reviving: 'bg-brand-secondary-400/15 text-brand-secondary-200 border-brand-secondary-400/30',
    terminating: 'bg-brand-main-600/50 text-white/65 border-brand-main-500/50',
    terminated: 'bg-brand-main-600/40 text-white/45 border-brand-main-500/40',
    failed: 'bg-brand-main-600/40 text-white/70 border-brand-main-500/50',
}

function formatTimeUntil(dateStr: string): string {
    const target = new Date(dateStr).getTime()
    const now = Date.now()
    const diff = target - now
    if (diff <= 0) return 'expired'
    const days = Math.floor(diff / (1000 * 60 * 60 * 24))
    const hours = Math.floor((diff % (1000 * 60 * 60 * 24)) / (1000 * 60 * 60))
    if (days > 0) return `${days}d ${hours}h`
    const mins = Math.floor((diff % (1000 * 60 * 60)) / (1000 * 60))
    return hours > 0 ? `${hours}h ${mins}m` : `${mins}m`
}

export function InstancesTab() {
    const { data, isLoading, error } = useSandboxInstances()
    const recreateMutation = useRecreateSandbox()
    const stopMutation = useStopSandbox()
    const reviveMutation = useReviveSandbox()
    const terminateMutation = useTerminateSandbox()
    const navigate = useNavigate()

    if (isLoading) {
        return (
            <div className="flex-1 flex items-center justify-center text-white/70">
                <Loader loaderText="Loading instances..." />
            </div>
        )
    }

    if (error) {
        return (
            <div className="flex-1 flex items-center justify-center text-red-400">
                Error loading instances: {error.message}
            </div>
        )
    }

    const instances = data?.instances ?? []

    const columns: ColumnConfig<SandboxInstance>[] = [
        {
            id: 'image',
            header: 'Image',
            width: 180,
            minWidth: 120,
            render: (inst) => (
                <span className="text-sm text-white/70">{inst.image}</span>
            ),
        },
        {
            id: 'name',
            header: 'Name',
            width: 150,
            minWidth: 100,
            render: (inst) => (
                <span className="text-sm text-white/80">
                    {inst.name?.trim() || '--'}
                </span>
            ),
        },
        {
            id: 'sessionId',
            header: 'Session',
            width: 150,
            minWidth: 120,
            render: (inst) => (
                <span className="font-mono text-xs text-white/60" title={inst.sessionId}>
                    {inst.sessionId.length > 12 ? inst.sessionId.slice(0, 12) + '...' : inst.sessionId}
                </span>
            ),
        },
        {
            id: 'status',
            header: 'Status',
            width: 110,
            minWidth: 90,
            render: (inst) => {
                const lifecycle = sandboxLifecycle(inst)
                if (lifecycle && lifecycle !== 'running') {
                    return (
                        <span className={`inline-flex items-center px-2 py-0.5 rounded text-xs font-medium border ${LIFECYCLE_STYLES[lifecycle] ?? LIFECYCLE_STYLES.running}`}>
                            {lifecycle}
                        </span>
                    )
                }
                return (
                    <span className={`inline-flex items-center px-2 py-0.5 rounded text-xs font-medium border ${STATUS_STYLES[inst.status] ?? STATUS_STYLES.stopped}`}>
                        {inst.status}
                    </span>
                )
            },
        },
        {
            id: 'revivable',
            header: 'Revivable',
            width: 100,
            minWidth: 80,
            render: (inst) => {
                if (inst.lifecycleState !== 'stopped' || !inst.revivableUntil) {
                    return <span className="text-xs text-white/20">--</span>
                }
                return (
                    <span className="text-xs text-white/50" title={`Until ${new Date(inst.revivableUntil).toLocaleString()}`}>
                        {formatTimeUntil(inst.revivableUntil)}
                    </span>
                )
            },
        },
        {
            id: 'ssh',
            header: 'SSH',
            width: 160,
            minWidth: 120,
            render: (inst) => {
                const isRunning = isSandboxRunning(inst)
                if (!isRunning) return <span className="text-xs text-white/20">--</span>
                return <SSHCell sandboxId={inst.id} />
            },
        },
        {
            id: 'createdAt',
            header: 'Created',
            width: 280,
            minWidth: 240,
            render: (inst) => (
                <span className="text-sm text-white/50">
                    {inst.createdAt ? new Date(inst.createdAt).toLocaleString() : '-'}
                </span>
            ),
        },
        {
            id: 'actions',
            header: '',
            width: 180,
            minWidth: 170,
            maxWidth: 220,
            resizable: false,
            render: (inst) => {
                const lifecycle = sandboxLifecycle(inst)
                const isRunning = isSandboxRunning(inst)
                const isStopped = isSandboxStopped(inst)
                const isFailed = lifecycle === 'failed' || inst.status === 'failed'
                const isTerminated = lifecycle === 'terminated'
                const isIntermediate = isSandboxIntermediate(inst)

                return (
                    <div className="flex items-center justify-end gap-1 whitespace-nowrap" data-row-actions>
                        {/* Shell — only when running */}
                        {isRunning && (
                            <button
                                onClick={() => navigate({ to: '/deployments/sandboxes', search: { tab: 'shell', sessionId: inst.sessionId } })}
                                className="p-1 rounded text-brand-secondary-400 hover:text-brand-secondary-300 hover:bg-brand-main-700/50 transition-colors"
                                title="Open Shell"
                            >
                                <Iconify.Icon icon="heroicons:command-line" className="size-4" />
                            </button>
                        )}
                        {/* Logs — running or stopped */}
                        {(isRunning || isStopped || isFailed) && (
                            <button
                                onClick={() => navigate({ to: '/deployments/sandboxes', search: { tab: 'logs', sessionId: inst.sessionId } })}
                                className="p-1 rounded text-brand-secondary-400 hover:text-brand-secondary-300 hover:bg-brand-main-700/50 transition-colors"
                                title="View Logs"
                            >
                                <Iconify.Icon icon="heroicons:document-text" className="size-4" />
                            </button>
                        )}
                        {/* Stop — only when running with lifecycle */}
                        {isRunning && (
                            <button
                                onClick={() =>
                                    stopMutation.mutate(inst.id, {
                                        onSuccess: () => toast.success('Sandbox stopped'),
                                        onError: (e) => toast.error(`Failed to stop: ${e.message}`),
                                    })
                                }
                                disabled={stopMutation.isPending}
                                className="p-1 rounded text-yellow-400 hover:text-yellow-300 hover:bg-yellow-500/10 transition-colors disabled:opacity-50"
                                title="Stop (preserves trooper)"
                            >
                                <Iconify.Icon icon="heroicons:pause" className="size-4" />
                            </button>
                        )}
                        {/* Revive — only when stopped */}
                        {isStopped && (
                            <button
                                onClick={() =>
                                    reviveMutation.mutate(inst.id, {
                                        onSuccess: () => toast.success('Sandbox revived'),
                                        onError: (e) => toast.error(`Failed to revive: ${e.message}`),
                                    })
                                }
                                disabled={reviveMutation.isPending}
                                className="p-1 rounded text-green-400 hover:text-green-300 hover:bg-green-500/10 transition-colors disabled:opacity-50"
                                title="Revive"
                            >
                                <Iconify.Icon icon="heroicons:play" className="size-4" />
                            </button>
                        )}
                        {(isRunning || isStopped || isFailed) && (
                            <button
                                onClick={() =>
                                    terminateMutation.mutate(inst.id, {
                                        onSuccess: () => toast.success('Sandbox terminated'),
                                        onError: (e) => toast.error(`Failed to terminate: ${e.message}`),
                                    })
                                }
                                disabled={terminateMutation.isPending}
                                className="p-1 rounded text-red-400 hover:text-red-300 hover:bg-red-500/10 transition-colors disabled:opacity-50"
                                title="Terminate (permanent)"
                            >
                                <Iconify.Icon icon="heroicons:x-circle" className="size-4" />
                            </button>
                        )}
                        {/* Legacy recreate — only for non-lifecycle stopped/failed */}
                        {!inst.lifecycleState && (inst.status === 'stopped' || inst.status === 'failed') && (
                            <button
                                onClick={() =>
                                    recreateMutation.mutate(
                                        { sandboxId: inst.id },
                                        {
                                            onSuccess: () => toast.success('Sandbox recreated'),
                                            onError: () => toast.error('Failed to recreate sandbox'),
                                        }
                                    )
                                }
                                disabled={recreateMutation.isPending}
                                className="p-1 rounded text-brand-secondary-400 hover:text-brand-secondary-300 hover:bg-brand-main-700/50 transition-colors disabled:opacity-50"
                                title="Recreate"
                            >
                                <Iconify.Icon icon="heroicons:arrow-path" className="size-4" />
                            </button>
                        )}
                        {/* Intermediate states — show spinner */}
                        {isIntermediate && (
                            <span className="text-xs text-white/40 animate-pulse">{lifecycle}...</span>
                        )}
                        {isTerminated && <span className="text-xs text-white/30">terminated</span>}
                    </div>
                )
            },
        },
    ]

    return (
        <div className="flex-1 min-h-0 w-full h-full overflow-hidden flex flex-col">
            <ResponsiveTable
                columns={columns}
                data={instances}
                enableResizing={true}
                minTableWidth="100%"
                emptyMessage={
                    <div className="flex flex-col items-center justify-center py-12">
                        <div className="relative mb-6">
                            <div className="absolute inset-0 bg-brand-secondary-500/20 rounded-full blur-xl" />
                            <div className="relative rounded-xl border border-brand-main-600 bg-brand-main-800/80 p-4">
                                <Iconify.Icon icon="heroicons:cube-transparent" className="size-8 text-brand-secondary-400" />
                            </div>
                        </div>
                        <h3 className="text-base font-medium text-white mb-2">No sandbox instances</h3>
                        <p className="text-sm text-white/50 max-w-sm text-center leading-relaxed">
                            Instances are created when agents with sandbox enabled run.
                        </p>
                    </div>
                }
                rowKey={(inst) => inst.id}
            />
        </div>
    )
}
