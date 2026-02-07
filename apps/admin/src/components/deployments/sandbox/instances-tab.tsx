import { useSandboxInstances, useDestroySandbox } from '@/hooks/deployments/use-sandbox'
import { Loader } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { ui } from '@everstack/ui'
import type { SandboxInstance } from '@/server/sandbox'
import { useNavigate } from '@tanstack/react-router'

const { Button } = ui

function statusBadge(status: string) {
    const colors: Record<string, string> = {
        pending: 'bg-yellow-500/20 text-yellow-400 border-yellow-500/30',
        running: 'bg-green-500/20 text-green-400 border-green-500/30',
        stopped: 'bg-gray-500/20 text-gray-400 border-gray-500/30',
        failed: 'bg-red-500/20 text-red-400 border-red-500/30',
    }
    return (
        <span className={`inline-flex items-center px-2 py-0.5 rounded text-xs font-medium border ${colors[status] ?? colors.stopped}`}>
            {status}
        </span>
    )
}

function truncateId(id: string): string {
    return id.length > 12 ? id.slice(0, 12) + '...' : id
}

export function InstancesTab() {
    const { data, isLoading, error } = useSandboxInstances()
    const destroyMutation = useDestroySandbox()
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

    if (instances.length === 0) {
        return (
            <div className="flex-1 flex flex-col items-center justify-center text-white/50 gap-2">
                <Iconify.Icon icon="heroicons:cube-transparent" className="size-10 text-white/30" />
                <p>No sandbox instances</p>
                <p className="text-sm text-white/30">Instances are created when agents with sandbox enabled run</p>
                <Button variant="outline" size="sm" className="mt-2" onClick={() => navigate({ to: '/deployments/sandboxes/new' })}>
                    Create Sandbox
                </Button>
            </div>
        )
    }

    return (
        <div className="p-4 overflow-y-auto">
            <div className="flex items-center justify-between mb-3">
                <span className="text-sm text-white/60">{instances.length} instance{instances.length !== 1 ? 's' : ''}</span>
                <Button variant="outline" size="sm" onClick={() => navigate({ to: '/deployments/sandboxes/new' })}>
                    Create Sandbox
                </Button>
            </div>
            <table className="w-full text-sm text-left">
                <thead>
                    <tr className="text-white/50 text-xs uppercase border-b border-brand-main-600">
                        <th className="py-2 px-3">ID</th>
                        <th className="py-2 px-3">Session</th>
                        <th className="py-2 px-3">Image</th>
                        <th className="py-2 px-3">Status</th>
                        <th className="py-2 px-3">Backend</th>
                        <th className="py-2 px-3">Created</th>
                        <th className="py-2 px-3">Actions</th>
                    </tr>
                </thead>
                <tbody>
                    {instances.map((inst: SandboxInstance) => (
                        <tr key={inst.id} className="border-b border-brand-main-700 hover:bg-brand-main-800/30">
                            <td className="py-2 px-3 font-mono text-white/80" title={inst.id}>
                                {truncateId(inst.id)}
                            </td>
                            <td className="py-2 px-3 font-mono text-white/60" title={inst.sessionId}>
                                {truncateId(inst.sessionId)}
                            </td>
                            <td className="py-2 px-3 text-white/70">{inst.image}</td>
                            <td className="py-2 px-3">{statusBadge(inst.status)}</td>
                            <td className="py-2 px-3 text-white/60">{inst.backend}</td>
                            <td className="py-2 px-3 text-white/50">
                                {inst.createdAt ? new Date(inst.createdAt).toLocaleString() : '-'}
                            </td>
                            <td className="py-2 px-3">
                                <div className="flex items-center gap-1">
                                    <button
                                        onClick={() => navigate({ to: '/deployments/sandboxes', search: { tab: 'shell', sessionId: inst.sessionId } })}
                                        className="p-1 rounded text-brand-secondary-400 hover:text-brand-secondary-300 hover:bg-brand-main-700/50 transition-colors"
                                        title="Open Shell"
                                    >
                                        <Iconify.Icon icon="heroicons:command-line" className="size-4" />
                                    </button>
                                    <button
                                        onClick={() => navigate({ to: '/deployments/sandboxes', search: { tab: 'logs', sessionId: inst.sessionId } })}
                                        className="p-1 rounded text-brand-secondary-400 hover:text-brand-secondary-300 hover:bg-brand-main-700/50 transition-colors"
                                        title="View Logs"
                                    >
                                        <Iconify.Icon icon="heroicons:document-text" className="size-4" />
                                    </button>
                                    {inst.status === 'running' && (
                                        <button
                                            onClick={() => destroyMutation.mutate(inst.sessionId)}
                                            disabled={destroyMutation.isPending}
                                            className="p-1 rounded text-red-400 hover:text-red-300 hover:bg-red-500/10 transition-colors disabled:opacity-50"
                                            title="Destroy"
                                        >
                                            <Iconify.Icon icon="heroicons:trash" className="size-4" />
                                        </button>
                                    )}
                                </div>
                            </td>
                        </tr>
                    ))}
                </tbody>
            </table>
        </div>
    )
}
