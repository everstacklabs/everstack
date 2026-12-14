import { Database } from 'lucide-react'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ListError } from '@/components/layout/shell/list-error'
import { useState } from 'react'
import { useVolumes, useCreateVolume, useDeleteVolume } from '@/hooks/deployments/use-sandbox'
import { Loader, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { ui } from '@everstack/ui'

const { Button, Input, Label, Dialog, DialogContent, DialogHeader, DialogTitle, DialogFooter } = ui

function formatDate(ts?: string | null): string {
    if (!ts) return '--'
    return new Date(ts).toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
}

function formatBytes(bytes: number): string {
    // Connect serializes 64-bit byte counts as decimal strings.
    let v = Number(bytes)
    if (!Number.isFinite(v) || v < 0) return 'Unavailable'
    if (!v) return '0 B'
    const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB', 'EiB']
    let i = 0
    while (v >= 1024 && i < units.length - 1) {
        v /= 1024
        i++
    }
    return `${v.toFixed(v < 10 && i > 0 ? 1 : 0)} ${units[i]}`
}

export function VolumesTab() {
    const [dialogOpen, setDialogOpen] = useState(false)
    const [newName, setNewName] = useState('')
    const [newSizeGb, setNewSizeGb] = useState('')

    const { data, isLoading, error, refetch } = useVolumes()
    const volumes = data?.volumes ?? []
    const createMutation = useCreateVolume()
    const deleteMutation = useDeleteVolume()

    const sizeGb = Number(newSizeGb)
    const validSize = Number.isSafeInteger(sizeGb) && sizeGb >= 0 && sizeGb < 2 ** 33
    const handleCreate = () => {
        if (!newName.trim()) {
            toast.error('Name is required')
            return
        }
        if (!validSize) return
        createMutation.mutate(
            {
                name: newName.trim(),
                sizeGb: sizeGb || undefined,
            },
            {
                onSuccess: () => {
                    toast.success(`Volume "${newName}" created`)
                    setDialogOpen(false)
                    setNewName('')
                    setNewSizeGb('')
                },
                onError: (err) => toast.error(err.message),
            },
        )
    }

    const handleDelete = (id: string, name: string) => {
        deleteMutation.mutate(id, {
            onSuccess: () => toast.success(`Volume "${name}" deleted`),
            onError: (err) => toast.error(err.message),
        })
    }

    return (
        <div className="flex flex-col h-full">
            {/* Controls */}
            <div className="flex items-center gap-3 px-4 py-2 border-b border-brand-main-600">
                <span className="text-xs text-white/40 light:text-black/40">{volumes.length} volume{volumes.length === 1 ? '' : 's'}</span>
                <div className="flex-1" />
                <Button size="sm" className="h-7" onClick={() => setDialogOpen(true)}>
                    <Iconify.Icon icon="heroicons:plus" className="size-3" />
                    New Volume
                </Button>
            </div>

            {/* Content */}
            <div className="flex-1 overflow-y-auto">
                {isLoading ? (
                    <div className="flex items-center justify-center h-full">
                        <Loader loaderText="Loading volumes..." />
                    </div>
                ) : error ? (
                    <ListError title="Couldn't load volumes" error={error} onRetry={refetch} />
                ) : volumes.length === 0 ? (
                    <ListEmpty icon={Database} title="No volumes">
                        Create a persistent volume to share data across sandboxes and survive restarts.
                    </ListEmpty>
                ) : (
                    <div className="p-4">
                        <table className="w-full text-sm">
                            <thead>
                                <tr className="border-b border-brand-main-600 text-white/40 light:text-black/40 text-xs uppercase">
                                    <th className="text-left py-2 px-3 font-medium">Name</th>
                                    <th className="text-left py-2 px-3 font-medium">ID</th>
                                    <th className="text-left py-2 px-3 font-medium">Last measured use</th>
                                    <th className="text-left py-2 px-3 font-medium">Configured size</th>
                                    <th className="text-left py-2 px-3 font-medium">Created</th>
                                    <th className="text-right py-2 px-3 font-medium">Actions</th>
                                </tr>
                            </thead>
                            <tbody>
                                {volumes.map((vol) => (
                                    <tr key={vol.id} className="border-b border-brand-main-700/50 hover:bg-brand-main-800/50">
                                        <td className="py-2.5 px-3 text-white/80 light:text-black/80 font-medium">{vol.name}</td>
                                        <td className="py-2.5 px-3 font-mono text-xs text-white/40 light:text-black/40 max-w-[180px] truncate" title={vol.id}>{vol.id}</td>
                                        <td className="py-2.5 px-3 text-white/50 light:text-black/50 text-xs">
                                            {vol.usageMeasuredAt ? (
                                                <>
                                                    <span>{formatBytes(vol.usedBytes ?? 0)}</span>
                                                    <time dateTime={vol.usageMeasuredAt} className="block text-[11px] text-muted-foreground">{formatDate(vol.usageMeasuredAt)}</time>
                                                </>
                                            ) : 'Not measured'}
                                        </td>
                                        <td className="py-2.5 px-3 text-white/50 light:text-black/50 text-xs">{Number(vol.sizeBytes) > 0 ? formatBytes(vol.sizeBytes ?? 0) : 'Unspecified'}</td>
                                        <td className="py-2.5 px-3 text-white/50 light:text-black/50 text-xs">{formatDate(vol.createdAt)}</td>
                                        <td className="py-2.5 px-3 text-right">
                                            <button
                                                onClick={() => handleDelete(vol.id, vol.name)}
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

            {/* Create Volume Dialog */}
            <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
                <DialogContent className="bg-brand-main-900 border-brand-main-600">
                    <DialogHeader>
                        <DialogTitle className="text-white light:text-brand-main-50">New Volume</DialogTitle>
                    </DialogHeader>
                    <div className="space-y-4 py-2">
                        <div className="space-y-1.5">
                            <Label htmlFor="volumeName" className="text-xs text-white/60 light:text-black/60">Name</Label>
                            <Input id="volumeName" value={newName} onChange={(e) => setNewName(e.target.value)} placeholder="e.g. shared-data" className="w-full" />
                            <p className="text-[10px] text-white/30 light:text-black/30">Mount it into a sandbox at create time via the volume mounts field.</p>
                        </div>
                        <div className="space-y-1.5">
                            <Label htmlFor="volumeSize" className="text-xs text-white/60 light:text-black/60">Volume size (GiB, optional)</Label>
                            <Input id="volumeSize" type="number" min={0} step={1} aria-invalid={!validSize} value={newSizeGb} onChange={(e) => setNewSizeGb(e.target.value)} placeholder="Unspecified" className="w-full" />
                            <p className="text-xs text-muted-foreground">Usage is sampled hourly when storage is connected. Storage estimates do not debit Cloud credits.</p>
                            {!validSize && <p role="alert" className="text-xs text-danger">Enter a whole number of GiB from 0 to 8,589,934,591.</p>}
                        </div>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => { setDialogOpen(false); setNewName(''); setNewSizeGb('') }}>Cancel</Button>
                        <Button onClick={handleCreate} disabled={createMutation.isPending || !newName.trim() || !validSize}>
                            {createMutation.isPending ? 'Creating...' : 'Create'}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    )
}
