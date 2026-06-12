import { useState } from 'react'
import { useSandboxInstances, useRecreateSandbox, useStopSandbox, useReviveSandbox, useTerminateSandbox, useDestroySandbox, useRecoverSandbox } from '@/hooks/deployments/use-sandbox'
import { useSandboxSSHInfo } from '@/hooks/deployments/use-sandbox-ssh'
import { Loader, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { ui } from '@everstack/ui'
import type { SandboxInstance } from '@/server/sandbox'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { useNavigate, type NavigateOptions } from '@tanstack/react-router'
import { isSandboxIntermediate, isSandboxRunning, isSandboxStopped, sandboxLifecycle, sandboxStatusLabel } from './lifecycle'

const {
    DropdownMenu,
    DropdownMenuTrigger,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuSeparator,
    AlertDialog,
    AlertDialogAction,
    AlertDialogCancel,
    AlertDialogContent,
    AlertDialogDescription,
    AlertDialogFooter,
    AlertDialogHeader,
    AlertDialogTitle,
} = ui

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
            data-row-actions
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
    // 'sleeping' is the reconciler's stopped vocabulary; same visual.
    sleeping: 'bg-brand-main-600/40 text-white/55 border-brand-main-500/40',
    reviving: 'bg-brand-secondary-400/15 text-brand-secondary-200 border-brand-secondary-400/30',
    archiving: 'bg-brand-main-700/50 text-white/40 border-brand-main-600/40',
    archived: 'bg-brand-main-700/60 text-white/35 border-brand-main-600/35',
    terminating: 'bg-brand-main-600/50 text-white/65 border-brand-main-500/50',
    terminated: 'bg-brand-main-600/40 text-white/45 border-brand-main-500/40',
    failed: 'bg-brand-main-600/40 text-white/70 border-brand-main-500/50',
    // Recoverable problem state: needs attention, so it pops harder
    // than terminal states while staying inside the brand palette.
    error: 'bg-brand-secondary-500/15 text-brand-secondary-100 border-brand-secondary-500/50',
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
    const { data, isLoading, error, refetch } = useSandboxInstances()
    const recreateMutation = useRecreateSandbox()
    const stopMutation = useStopSandbox()
    const reviveMutation = useReviveSandbox()
    const terminateMutation = useTerminateSandbox()
    const recoverMutation = useRecoverSandbox()
    const destroyMutation = useDestroySandbox()
    const navigate = useNavigate()
    // Holds the row queued for permanent deletion. Set when the user picks
    // Delete from the dropdown; the AlertDialog opens until confirmed/cancelled.
    const [deleteTarget, setDeleteTarget] = useState<SandboxInstance | null>(null)
    // Same pattern for Terminate — needs confirmation because it stops the
    // container/VM AND cascades to terminate any associated persistent agent.
    const [terminateTarget, setTerminateTarget] = useState<SandboxInstance | null>(null)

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
            id: 'labels',
            header: 'Labels',
            width: 200,
            minWidth: 120,
            render: (inst) => {
                const entries = Object.entries(inst.labels ?? {})
                if (entries.length === 0) return <span className="text-xs text-white/20">--</span>
                return (
                    <div className="flex flex-wrap gap-1">
                        {entries.slice(0, 3).map(([k, v]) => (
                            <span
                                key={k}
                                className="inline-flex items-center px-1.5 py-0.5 rounded text-xs bg-brand-main-700/50 text-brand-secondary-300 border border-brand-main-600/50 font-mono max-w-[140px] truncate"
                                title={`${k}=${v}`}
                            >
                                {k}={v}
                            </span>
                        ))}
                        {entries.length > 3 && (
                            <span className="text-xs text-white/30">+{entries.length - 3}</span>
                        )}
                    </div>
                )
            },
        },
        // The legacy session id column is intentionally gone: the UI is
        // sandbox-centric and the session id lives in the detail page's
        // troubleshooting block for support correlation.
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
                            {sandboxStatusLabel(inst)}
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
                const isTerminated = lifecycle === 'terminated'
                const isIntermediate = isSandboxIntermediate(inst)
                // Lifecycle is authoritative when present — falling back to
                // inst.status with an OR was the bug behind "I can terminate
                // an already-terminated sandbox": the status column isn't
                // overwritten on terminate, so a row that was failed→terminated
                // kept status='failed' and slipped past the showTerminate gate.
                const isFailed = inst.lifecycleState
                    ? lifecycle === 'failed' || lifecycle === 'error'
                    : inst.status === 'failed'

                // Intermediate states (provisioning/terminating/etc.) have no actions
                // — the Status column already conveys the in-flight state.
                if (isIntermediate) {
                    return <div aria-hidden className="h-full w-full" />
                }

                const goShell: NavigateOptions = { to: '/deployments/sandboxes/$sandboxId', params: { sandboxId: inst.id }, search: { tab: 'terminal' } }
                const goLogs: NavigateOptions = { to: '/deployments/sandboxes/$sandboxId', params: { sandboxId: inst.id }, search: { tab: 'logs' } }
                // Sandbox config lives on the owning agent's read model for
                // agent-owned sandboxes (single source of truth), but orphan
                // sandboxes have no agent to route to. There's no in-place
                // update RPC either, so for orphans we send the user to the
                // create page in "recreate from" mode — it pre-fills the form
                // from this sandbox's config. Either way, "Edit configuration"
                // always lands the user somewhere they can change the shape.
                const goEditConfig: NavigateOptions = inst.agentId
                    ? { to: '/deployments/agents/$agentId/settings', params: { agentId: inst.agentId }, search: { section: 'environment' } }
                    : { to: '/deployments/sandboxes/new', search: { from: inst.id } }

                const showShell = isRunning
                // Logs work live for running and historically for stopped/failed/terminated
                // (stream may be empty for terminated; the events tab covers history).
                const showLogs = isRunning || isStopped || isFailed || isTerminated
                // Edit configuration only makes sense for sandboxes that still
                // exist server-side — terminated rows have no live config to edit.
                const showEditConfig = !isTerminated
                const isArchived = inst.lifecycleState === 'archived' || inst.lifecycleState === 'archiving'
                const showStop = isRunning
                const showRevive = isStopped && !isArchived
                const showRestore = isArchived
                // Recover re-enters convergence for error rows: the VM died
                // or convergence exhausted retries; desired_state preserved.
                const showRecover = lifecycle === 'error' || lifecycle === 'failed'
                // Recreate spawns a new sandbox from the stored config — works for any
                // row whose DB record still exists (legacy stopped/failed + terminated).
                const showRecreate =
                    isTerminated || (!inst.lifecycleState && (inst.status === 'stopped' || inst.status === 'failed'))
                // Terminate acts on live rows; the same endpoint, called on a terminated
                // row, purges the DB record (sandbox_instances + child rows). Surface
                // that as "Delete" so the action label matches the effect.
                const showTerminate = isRunning || isStopped || isFailed
                const showDelete = isTerminated

                const hasViewActions = showShell || showLogs || showEditConfig
                const hasLifecycleActions = showStop || showRevive || showRecreate || showRestore || showRecover
                const hasDestructive = showTerminate || showDelete
                const hasAny = hasViewActions || hasLifecycleActions || hasDestructive

                if (!hasAny) {
                    return <div className="flex items-center justify-end pr-1" />
                }

                const pending = stopMutation.isPending || reviveMutation.isPending || terminateMutation.isPending || recreateMutation.isPending || recoverMutation.isPending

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
                                {showEditConfig && (
                                    <DropdownMenuItem
                                        onSelect={() => navigate(goEditConfig)}
                                        className="rounded text-white/75 hover:bg-brand-main-700 hover:text-white focus:bg-brand-main-700 focus:text-white cursor-pointer [&_svg]:text-brand-secondary-400"
                                    >
                                        <Iconify.Icon icon="heroicons:cog-6-tooth" className="size-4" />
                                        Edit configuration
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
                                {showRecover && (
                                    <DropdownMenuItem
                                        onSelect={() =>
                                            recoverMutation.mutate(inst.id, {
                                                onSuccess: () => toast.success('Recovery started'),
                                                onError: (e) => toast.error(`Failed to recover: ${e.message}`),
                                            })
                                        }
                                        className="rounded text-white/75 hover:bg-brand-main-700 hover:text-white focus:bg-brand-main-700 focus:text-white cursor-pointer [&_svg]:text-brand-secondary-400"
                                    >
                                        <Iconify.Icon icon="heroicons:arrow-path" className="size-4" />
                                        Recover
                                    </DropdownMenuItem>
                                )}
                                {showRestore && (
                                    <DropdownMenuItem
                                        onSelect={async () => {
                                            try {
                                                const { getApiBaseUrl } = await import('@/lib/api-url')
                                                const res = await fetch(`${getApiBaseUrl()}/v1/sandbox/instances/${inst.id}/restore`, {
                                                    method: 'POST', credentials: 'include',
                                                })
                                                if (!res.ok) throw new Error(await res.text())
                                                toast.success('Sandbox restore initiated')
                                            } catch (e) {
                                                toast.error(`Failed to restore: ${e instanceof Error ? e.message : 'unknown'}`)
                                            }
                                        }}
                                        className="rounded text-white/75 hover:bg-brand-main-700 hover:text-white focus:bg-brand-main-700 focus:text-white cursor-pointer [&_svg]:text-brand-secondary-400"
                                    >
                                        <Iconify.Icon icon="heroicons:archive-box-arrow-down" className="size-4" />
                                        Restore from Archive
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
                                        onSelect={() => setTerminateTarget(inst)}
                                        className="rounded text-red-400 hover:bg-red-500/10 hover:text-red-300 focus:bg-red-500/10 focus:text-red-300 cursor-pointer [&_svg]:text-red-400 hover:[&_svg]:text-red-300"
                                    >
                                        <Iconify.Icon icon="heroicons:x-circle" className="size-4" />
                                        Terminate
                                    </DropdownMenuItem>
                                )}
                                {showDelete && (
                                    <DropdownMenuItem
                                        onSelect={() => setDeleteTarget(inst)}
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
            {/* Inventory toolbar: count, manual refresh, create. */}
            <div className="flex items-center gap-2 px-3 py-2">
                <span className="text-xs text-white/45">
                    {instances.length} sandbox{instances.length === 1 ? '' : 'es'}
                </span>
                <div className="flex-1" />
                <button
                    onClick={() => refetch()}
                    className="flex items-center gap-1.5 px-2.5 py-1.5 text-xs rounded border border-brand-main-600 text-white/70 hover:text-white hover:bg-brand-main-700/60"
                    title="Refresh"
                >
                    <Iconify.Icon icon="heroicons:arrow-path" className="size-4" />
                    Refresh
                </button>
                <button
                    onClick={() => navigate({ to: '/deployments/sandboxes/new' })}
                    className="flex items-center gap-1.5 px-2.5 py-1.5 text-xs rounded bg-brand-secondary-600/20 border border-brand-secondary-500/40 text-brand-secondary-200 hover:bg-brand-secondary-600/30"
                >
                    <Iconify.Icon icon="heroicons:plus" className="size-4" />
                    Create sandbox
                </button>
            </div>
            <ResponsiveTable
                columns={columns}
                data={instances}
                enableResizing={true}
                minTableWidth="100%"
                onRowClick={(inst) => navigate({ to: '/deployments/sandboxes/$sandboxId', params: { sandboxId: inst.id } })}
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

            <AlertDialog
                open={!!terminateTarget}
                onOpenChange={(open) => {
                    if (!open && !terminateMutation.isPending) setTerminateTarget(null)
                }}
            >
                <AlertDialogContent className="bg-brand-main-900 border border-brand-main-700 text-brand-main-100 p-0 gap-0 sm:max-w-md shadow-2xl shadow-black/60">
                    <AlertDialogHeader className="p-5 pb-4 sm:text-left">
                        <div className="flex items-start gap-3">
                            <div className="shrink-0 size-9 rounded-md bg-red-500/10 border border-red-500/25 flex items-center justify-center">
                                <Iconify.Icon icon="heroicons:exclamation-triangle" className="size-5 text-red-400" />
                            </div>
                            <div className="flex-1 min-w-0">
                                <AlertDialogTitle className="text-white text-[15px] font-semibold leading-tight">
                                    Terminate sandbox?
                                </AlertDialogTitle>
                                <AlertDialogDescription className="mt-1.5 text-sm text-white/55 leading-relaxed">
                                    Stops{' '}
                                    <span className="font-mono text-xs px-1.5 py-0.5 rounded bg-brand-main-800 text-brand-secondary-300 border border-brand-main-700">
                                        {terminateTarget?.name?.trim() || terminateTarget?.sessionId || terminateTarget?.id}
                                    </span>{' '}
                                    and releases its compute resources back to the host. The record stays in this list with status{' '}
                                    <span className="text-white/75">terminated</span>, so you can recreate or delete it later.
                                </AlertDialogDescription>
                            </div>
                        </div>
                        {terminateTarget?.agentId && (
                            <div className="mt-4 rounded-md border border-brand-main-700 bg-brand-main-800/60 px-3 py-2.5 flex items-start gap-2">
                                <Iconify.Icon icon="heroicons:link" className="size-4 text-brand-secondary-400 shrink-0 mt-0.5" />
                                <p className="text-xs text-white/65 leading-relaxed">
                                    Bound to a persistent agent. The agent will also be marked as{' '}
                                    <span className="text-white/85 font-medium">terminated</span> and stop
                                    running. The agent definition itself stays in place.
                                </p>
                            </div>
                        )}
                    </AlertDialogHeader>
                    <AlertDialogFooter className="px-5 py-3 border-t border-brand-main-700 bg-brand-main-950/40 sm:justify-end gap-2">
                        <AlertDialogCancel
                            disabled={terminateMutation.isPending}
                            className="mt-0 h-8 px-3.5 text-sm bg-transparent border border-brand-main-600 text-white/75 hover:bg-brand-main-800 hover:text-white"
                        >
                            Cancel
                        </AlertDialogCancel>
                        <AlertDialogAction
                            disabled={terminateMutation.isPending}
                            onClick={(e) => {
                                e.preventDefault()
                                if (!terminateTarget) return
                                terminateMutation.mutate(terminateTarget.id, {
                                    onSuccess: () => {
                                        toast.success(
                                            terminateTarget.agentId
                                                ? 'Sandbox and agent terminated'
                                                : 'Sandbox terminated'
                                        )
                                        setTerminateTarget(null)
                                    },
                                    onError: (err) => toast.error(`Failed to terminate: ${err.message}`),
                                })
                            }}
                            className="h-8 px-3.5 text-sm bg-red-500/90 hover:bg-red-500 text-white border-0 inline-flex items-center gap-1.5 shadow-sm shadow-red-900/30"
                        >
                            {terminateMutation.isPending ? (
                                <>
                                    <Iconify.Icon icon="heroicons:arrow-path" className="size-3.5 animate-spin" />
                                    Terminating
                                </>
                            ) : (
                                <>
                                    <Iconify.Icon icon="heroicons:x-circle" className="size-3.5" />
                                    Terminate
                                </>
                            )}
                        </AlertDialogAction>
                    </AlertDialogFooter>
                </AlertDialogContent>
            </AlertDialog>

            <AlertDialog
                open={!!deleteTarget}
                onOpenChange={(open) => {
                    if (!open && !destroyMutation.isPending) setDeleteTarget(null)
                }}
            >
                <AlertDialogContent className="bg-brand-main-900 border border-brand-main-700 text-brand-main-100 p-0 gap-0 sm:max-w-md shadow-2xl shadow-black/60">
                    <AlertDialogHeader className="p-5 pb-4 sm:text-left">
                        <div className="flex items-start gap-3">
                            <div className="shrink-0 size-9 rounded-md bg-red-500/10 border border-red-500/25 flex items-center justify-center">
                                <Iconify.Icon icon="heroicons:trash" className="size-5 text-red-400" />
                            </div>
                            <div className="flex-1 min-w-0">
                                <AlertDialogTitle className="text-white text-[15px] font-semibold leading-tight">
                                    Delete sandbox permanently?
                                </AlertDialogTitle>
                                <AlertDialogDescription className="mt-1.5 text-sm text-white/55 leading-relaxed">
                                    Removes{' '}
                                    <span className="font-mono text-xs px-1.5 py-0.5 rounded bg-brand-main-800 text-brand-secondary-300 border border-brand-main-700">
                                        {deleteTarget?.name?.trim() || deleteTarget?.sessionId || deleteTarget?.id}
                                    </span>{' '}
                                    from this list.
                                </AlertDialogDescription>
                            </div>
                        </div>
                        <div className="mt-4 rounded-md border border-brand-main-700 bg-brand-main-800/60 px-3 py-2.5 flex items-start gap-2">
                            <Iconify.Icon icon="heroicons:exclamation-circle" className="size-4 text-red-400 shrink-0 mt-0.5" />
                            <p className="text-xs text-white/65 leading-relaxed">
                                Workspace data, snapshots, logs, and event history will be erased.
                                <span className="text-white/85"> This cannot be undone.</span>
                            </p>
                        </div>
                    </AlertDialogHeader>
                    <AlertDialogFooter className="px-5 py-3 border-t border-brand-main-700 bg-brand-main-950/40 sm:justify-end gap-2">
                        <AlertDialogCancel
                            disabled={destroyMutation.isPending}
                            className="mt-0 h-8 px-3.5 text-sm bg-transparent border border-brand-main-600 text-white/75 hover:bg-brand-main-800 hover:text-white"
                        >
                            Cancel
                        </AlertDialogCancel>
                        <AlertDialogAction
                            disabled={destroyMutation.isPending || !deleteTarget?.sessionId}
                            onClick={(e) => {
                                e.preventDefault()
                                if (!deleteTarget?.sessionId) return
                                destroyMutation.mutate(deleteTarget.sessionId, {
                                    onSuccess: () => {
                                        toast.success('Sandbox deleted')
                                        setDeleteTarget(null)
                                    },
                                    onError: (err) => toast.error(`Failed to delete: ${err.message}`),
                                })
                            }}
                            className="h-8 px-3.5 text-sm bg-red-500/90 hover:bg-red-500 text-white border-0 inline-flex items-center gap-1.5 shadow-sm shadow-red-900/30"
                        >
                            {destroyMutation.isPending ? (
                                <>
                                    <Iconify.Icon icon="heroicons:arrow-path" className="size-3.5 animate-spin" />
                                    Deleting
                                </>
                            ) : (
                                <>
                                    <Iconify.Icon icon="heroicons:trash" className="size-3.5" />
                                    Delete
                                </>
                            )}
                        </AlertDialogAction>
                    </AlertDialogFooter>
                </AlertDialogContent>
            </AlertDialog>
        </div>
    )
}
