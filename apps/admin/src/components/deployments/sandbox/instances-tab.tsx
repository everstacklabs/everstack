import { useState } from 'react'
import { useSandboxInstances, useRecreateSandbox, useStopSandbox, useReviveSandbox, useTerminateSandbox } from '@/hooks/deployments/use-sandbox'
import { useSandboxSSHInfo } from '@/hooks/deployments/use-sandbox-ssh'
import { Loader, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { ui } from '@everstack/ui'
import type { SandboxInstance } from '@/server/sandbox'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { useNavigate, type NavigateOptions } from '@tanstack/react-router'
import { isSandboxIntermediate, isSandboxRunning, isSandboxStopped, sandboxLifecycle } from './lifecycle'

const { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator } = ui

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
    // Prefer the explicit short_code/host fields over regex-parsing the
    // command. Falls back to the legacy parse path for instances on
    // older gateway builds that don't surface the new fields yet.
    const user = sshInfo.shortCode ?? sshInfo.connectionString?.match(/ssh\s+(\S+)@/)?.[1] ?? ''
    const host = sshInfo.host ?? sshInfo.connectionString?.match(/@(\S+)/)?.[1] ?? ''
    const shortLabel = user && host ? `${user}@${host}` : connStr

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

// ShortCodeCell renders the bitly-style identifier prominently, with a
// one-click copy. Empty/legacy rows show a muted "—" so the column
// stays a stable width.
function ShortCodeCell({ shortCode }: { shortCode?: string }) {
    const [copied, setCopied] = useState(false)
    if (!shortCode) return <span className="text-xs text-white/20">—</span>
    const handleCopy = () => {
        navigator.clipboard.writeText(shortCode)
        setCopied(true)
        setTimeout(() => setCopied(false), 1500)
    }
    return (
        <button
            onClick={handleCopy}
            className="inline-flex items-center gap-1.5 px-2 py-1 rounded text-xs font-mono bg-brand-main-700/40 text-brand-secondary-300 hover:bg-brand-main-700/70 transition-colors"
            title={`Copy short code (used as SSH user and preview-URL subdomain): ${shortCode}`}
        >
            <span>{shortCode}</span>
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
            id: 'shortCode',
            header: 'Code',
            width: 120,
            minWidth: 100,
            render: (inst) => <ShortCodeCell shortCode={inst.shortCode} />,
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
            width: 56,
            minWidth: 56,
            maxWidth: 56,
            resizable: false,
            render: (inst) => {
                const lifecycle = sandboxLifecycle(inst)
                const isRunning = isSandboxRunning(inst)
                const isStopped = isSandboxStopped(inst)
                const isFailed = lifecycle === 'failed' || inst.status === 'failed'
                const isTerminated = lifecycle === 'terminated'
                const isIntermediate = isSandboxIntermediate(inst)

                // Intermediate states (provisioning/terminating/etc.) have no actions
                // — the Status column already conveys the in-flight state.
                if (isIntermediate) {
                    return <div aria-hidden className="h-full w-full" />
                }

                const goShell: NavigateOptions = { to: '/deployments/sandboxes', search: { tab: 'shell', sessionId: inst.sessionId } }
                const goLogs: NavigateOptions = { to: '/deployments/sandboxes', search: { tab: 'logs', sessionId: inst.sessionId } }

                const showShell = isRunning
                // Logs work live for running and historically for stopped/failed/terminated
                // (stream may be empty for terminated; the events tab covers history).
                const showLogs = isRunning || isStopped || isFailed || isTerminated
                const showStop = isRunning
                const showRevive = isStopped
                // Recreate spawns a new sandbox from the stored config — works for any
                // row whose DB record still exists (legacy stopped/failed + terminated).
                const showRecreate =
                    isTerminated || (!inst.lifecycleState && (inst.status === 'stopped' || inst.status === 'failed'))
                // Terminate acts on live rows; the same endpoint, called on a terminated
                // row, purges the DB record (sandbox_instances + child rows). Surface
                // that as "Delete" so the action label matches the effect.
                const showTerminate = isRunning || isStopped || isFailed
                const showDelete = isTerminated

                const hasViewActions = showShell || showLogs
                const hasLifecycleActions = showStop || showRevive || showRecreate
                const hasDestructive = showTerminate || showDelete
                const hasAny = hasViewActions || hasLifecycleActions || hasDestructive

                if (!hasAny) {
                    return <div className="flex items-center justify-end pr-1" />
                }

                const pending = stopMutation.isPending || reviveMutation.isPending || terminateMutation.isPending || recreateMutation.isPending

                return (
                    <div className="flex items-center justify-end" data-row-actions>
                        <DropdownMenu>
                            <DropdownMenuTrigger asChild>
                                <button
                                    aria-label="Sandbox actions"
                                    disabled={pending}
                                    className="p-1 rounded text-white/60 hover:text-white hover:bg-brand-main-700/60 transition-colors disabled:opacity-50 focus:outline-none focus:ring-1 focus:ring-brand-secondary-400/40"
                                >
                                    <Iconify.Icon icon="heroicons:ellipsis-vertical" className="size-4" />
                                </button>
                            </DropdownMenuTrigger>
                            <DropdownMenuContent
                                align="end"
                                sideOffset={4}
                                className="w-44 bg-brand-main-800 border border-brand-main-600 text-brand-main-100 p-1 shadow-xl shadow-black/40"
                            >
                                {showShell && (
                                    <DropdownMenuItem
                                        onSelect={() => navigate(goShell)}
                                        className="rounded text-white/75 hover:bg-brand-main-700 hover:text-white focus:bg-brand-main-700 focus:text-white cursor-pointer [&_svg]:text-brand-secondary-400"
                                    >
                                        <Iconify.Icon icon="heroicons:command-line" className="size-4" />
                                        Open shell
                                    </DropdownMenuItem>
                                )}
                                {showLogs && (
                                    <DropdownMenuItem
                                        onSelect={() => navigate(goLogs)}
                                        className="rounded text-white/75 hover:bg-brand-main-700 hover:text-white focus:bg-brand-main-700 focus:text-white cursor-pointer [&_svg]:text-brand-secondary-400"
                                    >
                                        <Iconify.Icon icon="heroicons:document-text" className="size-4" />
                                        View logs
                                    </DropdownMenuItem>
                                )}
                                {hasViewActions && hasLifecycleActions && (
                                    <DropdownMenuSeparator className="bg-brand-main-600" />
                                )}
                                {showStop && (
                                    <DropdownMenuItem
                                        onSelect={() =>
                                            stopMutation.mutate(inst.id, {
                                                onSuccess: () => toast.success('Sandbox stopped'),
                                                onError: (e) => toast.error(`Failed to stop: ${e.message}`),
                                            })
                                        }
                                        className="rounded text-white/75 hover:bg-brand-main-700 hover:text-white focus:bg-brand-main-700 focus:text-white cursor-pointer [&_svg]:text-brand-secondary-400"
                                    >
                                        <Iconify.Icon icon="heroicons:pause" className="size-4" />
                                        Stop
                                    </DropdownMenuItem>
                                )}
                                {showRevive && (
                                    <DropdownMenuItem
                                        onSelect={() =>
                                            reviveMutation.mutate(inst.id, {
                                                onSuccess: () => toast.success('Sandbox revived'),
                                                onError: (e) => toast.error(`Failed to revive: ${e.message}`),
                                            })
                                        }
                                        className="rounded text-white/75 hover:bg-brand-main-700 hover:text-white focus:bg-brand-main-700 focus:text-white cursor-pointer [&_svg]:text-brand-secondary-400"
                                    >
                                        <Iconify.Icon icon="heroicons:play" className="size-4" />
                                        Revive
                                    </DropdownMenuItem>
                                )}
                                {showRecreate && (
                                    <DropdownMenuItem
                                        onSelect={() =>
                                            recreateMutation.mutate(
                                                { sandboxId: inst.id },
                                                {
                                                    onSuccess: () => toast.success('Sandbox recreated'),
                                                    onError: () => toast.error('Failed to recreate sandbox'),
                                                }
                                            )
                                        }
                                        className="rounded text-white/75 hover:bg-brand-main-700 hover:text-white focus:bg-brand-main-700 focus:text-white cursor-pointer [&_svg]:text-brand-secondary-400"
                                    >
                                        <Iconify.Icon icon="heroicons:arrow-path" className="size-4" />
                                        Recreate
                                    </DropdownMenuItem>
                                )}
                                {hasDestructive && (hasViewActions || hasLifecycleActions) && (
                                    <DropdownMenuSeparator className="bg-brand-main-600" />
                                )}
                                {showTerminate && (
                                    <DropdownMenuItem
                                        onSelect={() =>
                                            terminateMutation.mutate(inst.id, {
                                                onSuccess: () => toast.success('Sandbox terminated'),
                                                onError: (e) => toast.error(`Failed to terminate: ${e.message}`),
                                            })
                                        }
                                        className="rounded text-red-400 hover:bg-red-500/10 hover:text-red-300 focus:bg-red-500/10 focus:text-red-300 cursor-pointer [&_svg]:text-red-400 hover:[&_svg]:text-red-300"
                                    >
                                        <Iconify.Icon icon="heroicons:x-circle" className="size-4" />
                                        Terminate
                                    </DropdownMenuItem>
                                )}
                                {showDelete && (
                                    <DropdownMenuItem
                                        onSelect={() =>
                                            terminateMutation.mutate(inst.id, {
                                                onSuccess: () => toast.success('Sandbox record deleted'),
                                                onError: (e) => toast.error(`Failed to delete: ${e.message}`),
                                            })
                                        }
                                        className="rounded text-red-400 hover:bg-red-500/10 hover:text-red-300 focus:bg-red-500/10 focus:text-red-300 cursor-pointer [&_svg]:text-red-400 hover:[&_svg]:text-red-300"
                                    >
                                        <Iconify.Icon icon="heroicons:trash" className="size-4" />
                                        Delete
                                    </DropdownMenuItem>
                                )}
                            </DropdownMenuContent>
                        </DropdownMenu>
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
