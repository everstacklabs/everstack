import { useState } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { useStorageConfigs, useStorageUsage, useConfigureStorage, useDeleteStorageConfig } from '@/hooks/settings/use-storage'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { Button, Loader, toast } from '@everstack/ui/components'
import { Trash2, Plus } from 'lucide-react'

const {
    Card,
    CardHeader,
    CardTitle,
    CardDescription,
    CardContent,
    Input,
    Label,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
    DialogTrigger,
    Table,
    TableBody,
    TableCell,
    TableHead,
    TableHeader,
    TableRow,
    Badge,
    Progress,
} = ui

export const Route = createFileRoute('/settings/storage')({
    component: StorageSettingsPage,
})

function formatBytes(bytes: number | bigint): string {
    const b = typeof bytes === 'bigint' ? Number(bytes) : bytes
    if (b === 0) return '0 B'
    const units = ['B', 'KB', 'MB', 'GB', 'TB']
    const i = Math.floor(Math.log(b) / Math.log(1024))
    return `${(b / Math.pow(1024, i)).toFixed(1)} ${units[i]}`
}

function StorageSettingsPage() {
    const { data: configs, isLoading } = useStorageConfigs()
    const { data: usage } = useStorageUsage()
    const configureMutation = useConfigureStorage()
    const deleteMutation = useDeleteStorageConfig()

    const [dialogOpen, setDialogOpen] = useState(false)
    const [provider, setProvider] = useState('s3')
    const [bucket, setBucket] = useState('')
    const [region, setRegion] = useState('')
    const [endpoint, setEndpoint] = useState('')
    const [accessKeyId, setAccessKeyId] = useState('')
    const [secretAccessKey, setSecretAccessKey] = useState('')
    const [prefix, setPrefix] = useState('')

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
                prefix: prefix || undefined,
            })
            setDialogOpen(false)
            resetForm()
            toast.success('Storage configuration saved')
        } catch {
            // Error handled by mutation
        }
    }

    const resetForm = () => {
        setProvider('s3')
        setBucket('')
        setRegion('')
        setEndpoint('')
        setAccessKeyId('')
        setSecretAccessKey('')
        setPrefix('')
    }

    const handleDelete = async (id: string) => {
        if (!confirm('Are you sure you want to delete this storage configuration?')) return
        await deleteMutation.mutateAsync(id)
    }

    const bytesUsed = usage?.bytesUsed ? Number(usage.bytesUsed) : 0
    const bytesQuota = usage?.bytesQuota ? Number(usage.bytesQuota) : 0
    const usagePercent = bytesQuota > 0 ? (bytesUsed / bytesQuota) * 100 : 0

}

function StorageDialog({
    provider, setProvider,
    bucket, setBucket,
    region, setRegion,
    endpoint, setEndpoint,
    accessKeyId, setAccessKeyId,
    secretAccessKey, setSecretAccessKey,
    prefix, setPrefix,
    onSubmit, onCancel, isPending, error,
}: {
    provider: string; setProvider: (v: string) => void
    bucket: string; setBucket: (v: string) => void
    region: string; setRegion: (v: string) => void
    endpoint: string; setEndpoint: (v: string) => void
    accessKeyId: string; setAccessKeyId: (v: string) => void
    secretAccessKey: string; setSecretAccessKey: (v: string) => void
    prefix: string; setPrefix: (v: string) => void
    onSubmit: (e: React.FormEvent) => void
    onCancel: () => void
    isPending: boolean
    error: Error | null
}) {
    return (
        <DialogContent>
            <DialogHeader>
                <DialogTitle className="text-white">Configure Storage</DialogTitle>
                <DialogDescription className="text-brand-main-100">
                    Add a new object storage backend (S3, GCS, R2, MinIO)
                </DialogDescription>
            </DialogHeader>

            {error && (
                <div className="rounded-lg border border-red-500/20 bg-red-500/10 p-3 text-sm text-red-400">
                    {error.message}
                </div>
            )}

            <form onSubmit={onSubmit} className="space-y-4">
                <div className="space-y-2">
                    <Label htmlFor="provider" className="text-brand-main-200">Provider</Label>
                    <Select value={provider} onValueChange={setProvider}>
                        <SelectTrigger className="border-brand-main-700 bg-brand-main-900/60 text-white">
                            <SelectValue />
                        </SelectTrigger>
                        <SelectContent className="bg-brand-main-900/60 border-brand-main-700">
                            <SelectItem value="s3">Amazon S3</SelectItem>
                            <SelectItem value="gcs">Google Cloud Storage</SelectItem>
                            <SelectItem value="r2">Cloudflare R2</SelectItem>
                            <SelectItem value="minio">MinIO</SelectItem>
                        </SelectContent>
                    </Select>
                </div>
                <div className="space-y-2">
                    <Label htmlFor="bucket" className="text-brand-main-200">Bucket</Label>
                    <Input
                        id="bucket"
                        placeholder="my-bucket"
                        value={bucket}
                        onChange={(e) => setBucket(e.target.value)}
                        required
                        className="border-brand-main-700 bg-brand-main-900/60 text-white"
                    />
                </div>
                <div className="grid grid-cols-2 gap-4">
                    <div className="space-y-2">
                        <Label htmlFor="region" className="text-brand-main-200">Region</Label>
                        <Input
                            id="region"
                            placeholder="us-east-1"
                            value={region}
                            onChange={(e) => setRegion(e.target.value)}
                            className="border-brand-main-700 bg-brand-main-900/60 text-white"
                        />
                    </div>
                    <div className="space-y-2">
                        <Label htmlFor="endpoint" className="text-brand-main-200">Endpoint</Label>
                        <Input
                            id="endpoint"
                            placeholder="https://s3.amazonaws.com"
                            value={endpoint}
                            onChange={(e) => setEndpoint(e.target.value)}
                            className="border-brand-main-700 bg-brand-main-900/60 text-white"
                        />
                    </div>
                </div>
                <div className="grid grid-cols-2 gap-4">
                    <div className="space-y-2">
                        <Label htmlFor="access-key" className="text-brand-main-200">Access Key ID</Label>
                        <Input
                            id="access-key"
                            placeholder="AKIA..."
                            value={accessKeyId}
                            onChange={(e) => setAccessKeyId(e.target.value)}
                            className="border-brand-main-700 bg-brand-main-900/60 text-white"
                        />
                    </div>
                    <div className="space-y-2">
                        <Label htmlFor="secret-key" className="text-brand-main-200">Secret Access Key</Label>
                        <Input
                            id="secret-key"
                            type="password"
                            placeholder="Secret..."
                            value={secretAccessKey}
                            onChange={(e) => setSecretAccessKey(e.target.value)}
                            className="border-brand-main-700 bg-brand-main-900/60 text-white"
                        />
                    </div>
                </div>
                <div className="space-y-2">
                    <Label htmlFor="prefix" className="text-brand-main-200">Prefix (optional)</Label>
                    <Input
                        id="prefix"
                        placeholder="data/"
                        value={prefix}
                        onChange={(e) => setPrefix(e.target.value)}
                        className="border-brand-main-700 bg-brand-main-900/60 text-white"
                    />
                </div>
                <DialogFooter>
                    <Button type="button" variant="ghost" onClick={onCancel} className="text-white/60">
                        Cancel
                    </Button>
                    <Button type="submit" variant="default" disabled={isPending}>
                        {isPending ? 'Saving...' : 'Save Configuration'}
                    </Button>
                </DialogFooter>
            </form>
        </DialogContent>
    )
}
