import { useState } from 'react'
import { useConfigureStorage } from '@/hooks/settings/use-storage'
import { StorageProvider } from '@/server/storage'
import { Button, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'

const {
    Input,
    Label,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
    Sheet,
    SheetContent,
    SheetHeader,
    SheetTitle,
    SheetBody,
} = ui

/**
 * The sheet that adds a storage backend. It lived in the topbar; the Storage
 * page now opens it from its own row and from the empty state.
 */
export function AddStorageConfigSheet({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
    const configureMutation = useConfigureStorage()
    const [provider, setProvider] = useState<StorageProvider>(StorageProvider.S3)
    const [bucket, setBucket] = useState('')
    const [region, setRegion] = useState('')
    const [endpoint, setEndpoint] = useState('')
    const [accessKeyId, setAccessKeyId] = useState('')
    const [secretAccessKey, setSecretAccessKey] = useState('')
    const [pathPrefix, setPathPrefix] = useState('')

    const resetForm = () => {
        setProvider(StorageProvider.S3)
        setBucket('')
        setRegion('')
        setEndpoint('')
        setAccessKeyId('')
        setSecretAccessKey('')
        setPathPrefix('')
    }

    const handleCreate = async (e: React.FormEvent) => {
        e.preventDefault()
        try {
            await configureMutation.mutateAsync({
                provider,
                bucket,
                region: region || undefined,
                endpoint: endpoint || undefined,
                accessKeyId: accessKeyId || undefined,
                secretAccessKey: secretAccessKey || undefined,
                pathPrefix: pathPrefix || undefined,
            })
            onOpenChange(false)
            resetForm()
            toast.success('Storage configuration saved')
        } catch {
            toast.error('Failed to save storage configuration')
        }
    }

    return (
        <Sheet open={open} onOpenChange={onOpenChange}>
            <SheetContent side="right" className="min-w-[480px]">
                <SheetHeader>
                    <SheetTitle>Configure storage</SheetTitle>
                </SheetHeader>

                {configureMutation.error && (
                    <div className="mx-4 rounded-lg border border-danger-border bg-danger-surface p-3 text-sm text-danger">
                        {(configureMutation.error as Error).message}
                    </div>
                )}

                <SheetBody>
                    <form onSubmit={handleCreate} className="space-y-4 py-4">
                        <div className="space-y-2">
                            <Label className="text-brand-main-200">Provider</Label>
                            <Select value={String(provider)} onValueChange={(v) => setProvider(Number(v) as StorageProvider)}>
                                <SelectTrigger>
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                    <SelectItem value={String(StorageProvider.S3)}>Amazon S3</SelectItem>
                                    <SelectItem value={String(StorageProvider.GCS)}>Google Cloud Storage</SelectItem>
                                    <SelectItem value={String(StorageProvider.R2)}>Cloudflare R2</SelectItem>
                                    <SelectItem value={String(StorageProvider.MINIO)}>MinIO</SelectItem>
                                </SelectContent>
                            </Select>
                        </div>
                        <div className="space-y-2">
                            <Label className="text-brand-main-200">Bucket</Label>
                            <Input placeholder="my-bucket" value={bucket} onChange={(e) => setBucket(e.target.value)} required />
                        </div>
                        <div className="grid grid-cols-2 gap-4">
                            <div className="space-y-2">
                                <Label className="text-brand-main-200">Region</Label>
                                <Input placeholder="us-east-1" value={region} onChange={(e) => setRegion(e.target.value)} />
                            </div>
                            <div className="space-y-2">
                                <Label className="text-brand-main-200">Endpoint</Label>
                                <Input
                                    placeholder="https://s3.amazonaws.com"
                                    value={endpoint}
                                    onChange={(e) => setEndpoint(e.target.value)}
                                />
                            </div>
                        </div>
                        <div className="grid grid-cols-2 gap-4">
                            <div className="space-y-2">
                                <Label className="text-brand-main-200">Access key ID</Label>
                                <Input placeholder="AKIA..." value={accessKeyId} onChange={(e) => setAccessKeyId(e.target.value)} />
                            </div>
                            <div className="space-y-2">
                                <Label className="text-brand-main-200">Secret access key</Label>
                                <Input
                                    type="password"
                                    placeholder="Secret..."
                                    value={secretAccessKey}
                                    onChange={(e) => setSecretAccessKey(e.target.value)}
                                />
                            </div>
                        </div>
                        <div className="space-y-2">
                            <Label className="text-brand-main-200">Path prefix (optional)</Label>
                            <Input placeholder="data/" value={pathPrefix} onChange={(e) => setPathPrefix(e.target.value)} />
                        </div>
                        <div className="mt-6 flex justify-end gap-3 border-t border-[var(--es-edge)] pt-4">
                            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                                Cancel
                            </Button>
                            <Button type="submit" disabled={configureMutation.isPending}>
                                {configureMutation.isPending ? 'Saving...' : 'Save configuration'}
                            </Button>
                        </div>
                    </form>
                </SheetBody>
            </SheetContent>
        </Sheet>
    )
}
