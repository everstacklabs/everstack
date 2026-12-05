import { useState } from 'react'
import { useSandboxWebhooks, useDeleteWebhook } from '@/hooks/deployments/use-sandbox'
import { useSandboxContext, SandboxSessionPicker } from './sandbox-context'
import { Loader, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { CreateWebhookDialog } from './create-webhook-dialog'


// ─── Helpers ──────────────────────────────────────────────────────────

function formatDate(ts?: string | null): string {
    if (!ts) return '--'
    return new Date(ts).toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
}

const STATUS_STYLES: Record<string, string> = {
    enabled: 'bg-success-surface-strong text-success border-success-border',
    disabled: 'bg-gray-500/20 text-gray-400 light:text-gray-600 border-gray-500/30',
}

// ─── Main Component ─────────────────────────────────────────────────

export function WebhooksTab() {
    const [dialogOpen, setDialogOpen] = useState(false)

    const { activeSessionId: sessionId } = useSandboxContext()

    const { data: webhookData, isLoading, error } = useSandboxWebhooks(sessionId)
    const webhooks = webhookData?.webhooks ?? []
    const deleteMutation = useDeleteWebhook()

    const handleDelete = (webhookId: string, name: string) => {
        deleteMutation.mutate(webhookId, {
            onSuccess: () => toast.success(`Webhook "${name}" deleted`),
            onError: (err) => toast.error(err.message),
        })
    }

    const handleCopyUrl = (url: string) => {
        navigator.clipboard.writeText(url)
        toast.success('URL copied to clipboard')
    }


    return (
        <div className="flex flex-col h-full">
            {/* Controls */}
            <div className="flex items-center gap-3 px-4 py-2 border-b border-brand-main-600">
                <SandboxSessionPicker />

                <div className="flex-1" />

                <button
                    onClick={() => setDialogOpen(true)}
                    disabled={!sessionId}
                    className="flex items-center gap-1 text-xs bg-brand-secondary-600/20 text-brand-secondary-300 border border-brand-secondary-500/30 rounded px-2.5 py-1 hover:bg-brand-secondary-600/30 disabled:opacity-50"
                >
                    <Iconify.Icon icon="heroicons:plus" className="size-3" />
                    New Webhook
                </button>
            </div>

            {/* Content */}
            <div className="flex-1 overflow-y-auto">
                {!sessionId ? (
                    <div className="flex flex-col items-center justify-center h-full pb-16">
                        <div className="relative mb-6">
                            <div className="absolute inset-0 bg-brand-secondary-500/20 rounded-full blur-xl" />
                            <div className="relative rounded-xl border border-brand-main-600 bg-brand-main-800/80 p-4">
                                <Iconify.Icon icon="heroicons:bolt" className="size-8 text-brand-secondary-400" />
                            </div>
                        </div>
                        <h3 className="text-base font-medium text-white light:text-brand-main-50 mb-2">No session selected</h3>
                        <p className="text-sm text-white/50 light:text-black/50 max-w-sm text-center leading-relaxed">
                            Select a running session to manage webhooks.
                        </p>
                    </div>
                ) : isLoading ? (
                    <div className="flex-1 flex items-center justify-center h-full">
                        <Loader loaderText="Loading webhooks..." />
                    </div>
                ) : error ? (
                    <div className="flex items-center justify-center h-full text-danger text-sm">
                        Error loading webhooks: {error.message}
                    </div>
                ) : webhooks.length === 0 ? (
                    <div className="flex flex-col items-center justify-center h-full pb-16">
                        <div className="relative mb-6">
                            <div className="absolute inset-0 bg-brand-secondary-500/20 rounded-full blur-xl" />
                            <div className="relative rounded-xl border border-brand-main-600 bg-brand-main-800/80 p-4">
                                <Iconify.Icon icon="heroicons:bolt" className="size-8 text-brand-secondary-400" />
                            </div>
                        </div>
                        <h3 className="text-base font-medium text-white light:text-brand-main-50 mb-2">No webhooks</h3>
                        <p className="text-sm text-white/50 light:text-black/50 max-w-sm text-center leading-relaxed">
                            Create a webhook to trigger sandbox commands via HTTP.
                        </p>
                    </div>
                ) : (
                    <div className="p-4">
                        <table className="w-full text-sm">
                            <thead>
                                <tr className="border-b border-brand-main-600 text-white/40 light:text-black/40 text-xs uppercase">
                                    <th className="text-left py-2 px-3 font-medium">Name</th>
                                    <th className="text-left py-2 px-3 font-medium">Path</th>
                                    <th className="text-left py-2 px-3 font-medium">Command</th>
                                    <th className="text-left py-2 px-3 font-medium">Status</th>
                                    <th className="text-left py-2 px-3 font-medium">Triggers</th>
                                    <th className="text-left py-2 px-3 font-medium">Rate Limit</th>
                                    <th className="text-left py-2 px-3 font-medium">Last Triggered</th>
                                    <th className="text-right py-2 px-3 font-medium">Actions</th>
                                </tr>
                            </thead>
                            <tbody>
                                {webhooks.map((wh) => (
                                    <tr
                                        key={wh.id}
                                        className="border-b border-brand-main-700/50 hover:bg-brand-main-800/50"
                                    >
                                        <td className="py-2.5 px-3 text-white/80 light:text-black/80 font-medium">{wh.name}</td>
                                        <td className="py-2.5 px-3">
                                            {wh.path ? (
                                                <button
                                                    onClick={() => handleCopyUrl(`/wh/${wh.path}`)}
                                                    className="flex items-center gap-1 text-brand-secondary-400 hover:text-brand-secondary-300 font-mono text-xs group"
                                                    title="Click to copy"
                                                >
                                                    <span className="max-w-[180px] truncate">/wh/{wh.path}</span>
                                                    <Iconify.Icon icon="heroicons:clipboard" className="size-3 opacity-0 group-hover:opacity-100 transition-opacity" />
                                                </button>
                                            ) : (
                                                <span className="text-white/30 light:text-black/30 text-xs">--</span>
                                            )}
                                        </td>
                                        <td className="py-2.5 px-3 font-mono text-xs text-white/50 light:text-black/50 max-w-[160px] truncate">
                                            {wh.command}
                                        </td>
                                        <td className="py-2.5 px-3">
                                            <span className={`inline-flex items-center px-2 py-0.5 rounded text-xs font-medium border ${STATUS_STYLES[wh.enabled ? 'enabled' : 'disabled']}`}>
                                                {wh.enabled ? 'enabled' : 'disabled'}
                                            </span>
                                        </td>
                                        <td className="py-2.5 px-3 text-white/50 light:text-black/50 text-xs">
                                            {wh.triggerCount}
                                            {wh.errorCount > 0 && (
                                                <span className="text-danger ml-1">({wh.errorCount} err)</span>
                                            )}
                                        </td>
                                        <td className="py-2.5 px-3 text-white/50 light:text-black/50 text-xs">{wh.rateLimitRpm}/min</td>
                                        <td className="py-2.5 px-3 text-white/50 light:text-black/50 text-xs">{formatDate(wh.lastTriggeredAt)}</td>
                                        <td className="py-2.5 px-3 text-right">
                                            <button
                                                onClick={() => handleDelete(String(wh.id), wh.name)}
                                                disabled={deleteMutation.isPending}
                                                className="p-1 rounded text-danger hover:bg-danger-surface transition-colors disabled:opacity-50"
                                                title="Delete"
                                            >
                                                <Iconify.Icon icon="heroicons:trash" className="size-4" />
                                            </button>
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </div>

            {sessionId && <CreateWebhookDialog sessionId={sessionId} open={dialogOpen} onOpenChange={setDialogOpen} />}
        </div>
    )
}
