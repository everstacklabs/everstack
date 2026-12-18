import { useState } from 'react'
import { useCreateWebhook } from '@/hooks/deployments/use-sandbox'
import { toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { ui } from '@everstack/ui'

const { Button, Input, Label, Dialog, DialogContent, DialogHeader, DialogTitle, DialogFooter, Switch } = ui

// The "New webhook" dialog plus the one-time secret it reveals, shared by
// the Activity page and the legacy tab.
export function CreateWebhookDialog({ sessionId, open, onOpenChange }: {
    sessionId: string
    open: boolean
    onOpenChange: (open: boolean) => void
}) {
    const [secretDialogOpen, setSecretDialogOpen] = useState(false)
    const [createdSecret, setCreatedSecret] = useState('')
    const [newName, setNewName] = useState('')
    const [newCommand, setNewCommand] = useState('')
    const [newTimeout, setNewTimeout] = useState('300')
    const [newRateLimit, setNewRateLimit] = useState('60')
    const [newAutoRecreate, setNewAutoRecreate] = useState(false)
    const createMutation = useCreateWebhook()

    const handleCreate = () => {
        if (!newName.trim() || !newCommand.trim()) {
            toast.error('Name and command are required')
            return
        }
        // Generate a path slug from the name
        const pathSlug = newName.trim().toLowerCase().replace(/[^a-z0-9-]/g, '-').replace(/-+/g, '-')
        createMutation.mutate(
            {
                sessionId,
                name: newName.trim(),
                path: pathSlug,
                command: newCommand.trim(),
                timeoutSeconds: parseInt(newTimeout, 10) || 300,
                rateLimitRpm: parseInt(newRateLimit, 10) || 60,
                autoRecreate: newAutoRecreate,
            },
            {
                onSuccess: (data) => {
                    toast.success(`Webhook "${newName}" created`)
                    onOpenChange(false)
                    resetForm()
                    // Show secret dialog
                    if (data.secret) {
                        setCreatedSecret(data.secret)
                        setSecretDialogOpen(true)
                    }
                },
                onError: (err) => toast.error(err.message),
            }
        )
    }

    const handleCopySecret = () => {
        navigator.clipboard.writeText(createdSecret)
        toast.success('Secret copied to clipboard')
    }

    const resetForm = () => {
        setNewName('')
        setNewCommand('')
        setNewTimeout('300')
        setNewRateLimit('60')
        setNewAutoRecreate(false)
    }

    return (
        <>
            {/* Create Webhook Dialog */}
            <Dialog open={open} onOpenChange={(next) => { onOpenChange(next); if (!next) resetForm() }}>
                <DialogContent className="bg-brand-main-900 border-brand-main-600">
                    <DialogHeader>
                        <DialogTitle className="text-white light:text-brand-main-50">New Webhook</DialogTitle>
                    </DialogHeader>
                    <div className="space-y-4 py-2">
                        <div className="space-y-1.5">
                            <Label htmlFor="webhookName" className="text-xs text-white/60 light:text-black/60">Name</Label>
                            <Input
                                id="webhookName"
                                value={newName}
                                onChange={(e) => setNewName(e.target.value)}
                                placeholder="e.g. deploy-hook"
                                className="w-full"
                            />
                        </div>
                        <div className="space-y-1.5">
                            <Label htmlFor="webhookCommand" className="text-xs text-white/60 light:text-black/60">Command</Label>
                            <Input
                                id="webhookCommand"
                                value={newCommand}
                                onChange={(e) => setNewCommand(e.target.value)}
                                placeholder="sh deploy.sh"
                                className="w-full font-mono"
                            />
                            <p className="text-[10px] text-white/30 light:text-black/30">Webhook body is available as $WEBHOOK_BODY env var</p>
                        </div>
                        <div className="grid grid-cols-2 gap-4">
                            <div className="space-y-1.5">
                                <Label htmlFor="webhookTimeout" className="text-xs text-white/60 light:text-black/60">Timeout (seconds)</Label>
                                <Input
                                    id="webhookTimeout"
                                    type="number"
                                    value={newTimeout}
                                    onChange={(e) => setNewTimeout(e.target.value)}
                                    min={1}
                                    max={3600}
                                    className="w-full"
                                />
                            </div>
                            <div className="space-y-1.5">
                                <Label htmlFor="webhookRateLimit" className="text-xs text-white/60 light:text-black/60">Rate Limit (req/min)</Label>
                                <Input
                                    id="webhookRateLimit"
                                    type="number"
                                    value={newRateLimit}
                                    onChange={(e) => setNewRateLimit(e.target.value)}
                                    min={1}
                                    max={1000}
                                    className="w-full"
                                />
                            </div>
                        </div>
                        <div className="flex items-center gap-2">
                            <Switch
                                checked={newAutoRecreate}
                                onCheckedChange={setNewAutoRecreate}
                            />
                            <Label className="text-xs text-white/60 light:text-black/60">Auto-recreate sandbox if destroyed</Label>
                        </div>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => { onOpenChange(false); resetForm() }}>
                            Cancel
                        </Button>
                        <Button
                            onClick={handleCreate}
                            disabled={createMutation.isPending || !newName || !newCommand}
                        >
                            {createMutation.isPending ? 'Creating...' : 'Create'}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            {/* Secret Display Dialog */}
            <Dialog open={secretDialogOpen} onOpenChange={setSecretDialogOpen}>
                <DialogContent className="bg-brand-main-900 border-brand-main-600">
                    <DialogHeader>
                        <DialogTitle className="text-white light:text-brand-main-50">Webhook Secret</DialogTitle>
                    </DialogHeader>
                    <div className="space-y-3 py-2">
                        <div className="flex items-center gap-2 p-3 bg-warning-surface border border-warning-border rounded text-warning text-xs">
                            <Iconify.Icon icon="heroicons:exclamation-triangle" className="size-4 shrink-0" />
                            <p>Save this secret now. It will not be shown again.</p>
                        </div>
                        <div className="relative">
                            <pre className="p-3 bg-brand-main-800 border border-brand-main-600 rounded font-mono text-sm text-white/80 light:text-black/80 break-all pr-10">
                                {createdSecret}
                            </pre>
                            <button
                                onClick={handleCopySecret}
                                className="absolute top-2 right-2 p-1.5 rounded bg-brand-main-700 hover:bg-brand-main-600 text-white/50 light:text-black/50 hover:text-white light:hover:text-brand-main-50 transition-colors"
                                title="Copy to clipboard"
                            >
                                <Iconify.Icon icon="heroicons:clipboard" className="size-4" />
                            </button>
                        </div>
                        <p className="text-[11px] text-white/40 light:text-black/40">
                            Include this in your requests as: <code className="text-white/60 light:text-black/60">X-Webhook-Signature: sha256=hmac(secret, body)</code>
                        </p>
                    </div>
                    <DialogFooter>
                        <Button onClick={() => { setSecretDialogOpen(false); setCreatedSecret('') }}>
                            Done
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </>
    )
}
