import { SlidingTabsList, SEGMENTED_LIST_CLASS, SEGMENTED_TRIGGER_CLASS } from '@/components/layout/shell/sliding-tabs'
import { useState, useMemo } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import {
    useStorageConfigs,
    useStorageUsage,
    useUpdateStorageConfig,
    useDeleteStorageConfig,
    useStorageObjects,
    useDeleteObject,
    useDownloadObject,
    useSyncObjects,
} from '@/hooks/settings/use-storage'
import { StorageProvider, ObjectPurpose } from '@/server/storage'
import type { StorageConfig, StorageObject } from '@/server/storage'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { Button, toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { Trash2, Download, Folder, File, ChevronRight, Pencil } from 'lucide-react'
import { formatTimestamp } from '@everstack/utils/functions/index'
import { storageConfigActionPolicy } from './-storage-config-view-model'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PrimaryAction, QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { usePermissions } from '@/hooks/auth'
import { AddStorageConfigSheet } from './-add-storage-config-sheet'

const {
    Input,
    Label,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
    Badge,
    Progress,
    Tabs,
    TabsTrigger,
    TabsContent,
    Sheet,
    SheetContent,
    SheetDescription,
    SheetHeader,
    SheetTitle,
    SheetBody,
} = ui

export const Route = createFileRoute('/storage/overview')({
    component: StoragePage,
})

function formatBytes(bytes: number | bigint): string {
    const b = typeof bytes === 'bigint' ? Number(bytes) : bytes
    if (b === 0) return '0 B'
    const units = ['B', 'KB', 'MB', 'GB', 'TB']
    const i = Math.floor(Math.log(b) / Math.log(1024))
    return `${(b / Math.pow(1024, i)).toFixed(1)} ${units[i]}`
}

const PROVIDER_LABELS: Record<number, string> = {
    [StorageProvider.S3]: 'S3',
    [StorageProvider.GCS]: 'GCS',
    [StorageProvider.R2]: 'R2',
    [StorageProvider.MINIO]: 'MINIO',
    [StorageProvider.EVERSTACK]: 'Everstack Storage',
}

/** Purpose is informational, so every purpose badge stays neutral. */
const PURPOSE_BADGE = 'bg-[var(--es-hover)] text-brand-main-300'

const PURPOSE_LABELS: Record<number, string> = {
    [ObjectPurpose.DATASET]: 'dataset',
    [ObjectPurpose.ARTIFACT]: 'artifact',
    [ObjectPurpose.UPLOAD]: 'upload',
    [ObjectPurpose.EVAL_RESULT]: 'eval result',
}



// ─── Folder hierarchy types & helpers ────────────────────────────────

type FolderEntry = { type: 'folder'; name: string }
type FileEntry = { type: 'file'; name: string; object: StorageObject }
type DirEntry = FolderEntry | FileEntry

const TENANT_PREFIX_RE = /^tenants\/[^/]+\//

function stripTenantPrefix(key: string): string {
    return key.replace(TENANT_PREFIX_RE, '')
}

function getEntriesForPath(objects: StorageObject[], path: string[]): DirEntry[] {
    const prefix = path.length > 0 ? path.join('/') + '/' : ''
    const folders = new Set<string>()
    const files: FileEntry[] = []

    for (const obj of objects) {
        const key = stripTenantPrefix(obj.key)
        if (!key.startsWith(prefix)) continue

        const rest = key.slice(prefix.length)
        if (!rest) continue

        const slashIdx = rest.indexOf('/')
        if (slashIdx === -1) {
            files.push({ type: 'file', name: rest, object: obj })
        } else {
            folders.add(rest.slice(0, slashIdx))
        }
    }

    const folderEntries: FolderEntry[] = Array.from(folders)
        .sort()
        .map((name) => ({ type: 'folder', name }))

    files.sort((a, b) => a.name.localeCompare(b.name))

    return [...folderEntries, ...files]
}

// ─── Main page ───────────────────────────────────────────────────────

function StoragePage() {
    const { can } = usePermissions()
    // The topbar's Add storage config asked for resource:create; the row keeps it.
    const canCreate = can('resource:create')
    const [adding, setAdding] = useState(false)
    const onAdd = canCreate ? () => setAdding(true) : undefined

    return (
        <div className="flex h-full w-full flex-col">
            <div className="flex flex-1 flex-col space-y-4 overflow-y-auto">
                <Tabs defaultValue="configurations" className="flex h-full w-full flex-1 flex-col">
                    <PageToolbar>
                        <SlidingTabsList className={SEGMENTED_LIST_CLASS}>
                            <TabsTrigger className={SEGMENTED_TRIGGER_CLASS} value="configurations">Configurations</TabsTrigger>
                            <TabsTrigger className={SEGMENTED_TRIGGER_CLASS} value="objects">Objects</TabsTrigger>
                            <TabsTrigger className={SEGMENTED_TRIGGER_CLASS} value="usage">Usage</TabsTrigger>
                        </SlidingTabsList>
                        <span className="ml-auto" />
                        {onAdd && <PrimaryAction label="Add storage config" className="h-7" onClick={onAdd} />}
                    </PageToolbar>

                    <TabsContent value="configurations" className="mt-4 flex flex-1 flex-col space-y-6">
                        <ConfigurationsTab onAdd={onAdd} />
                    </TabsContent>

                    <TabsContent value="objects" className="mt-4 flex flex-1 flex-col space-y-6">
                        <ObjectsTab />
                    </TabsContent>

                    <TabsContent value="usage" className="mt-4 flex flex-1 flex-col space-y-6">
                        <UsageTab />
                    </TabsContent>
                </Tabs>
            </div>
            {canCreate && <AddStorageConfigSheet open={adding} onOpenChange={setAdding} />}
        </div>
    )
}

// ─── Configurations Tab ─────────────────────────────────────────────

function ConfigurationsTab({ onAdd }: { onAdd?: () => void }) {
    const { data: configs, isLoading } = useStorageConfigs()
    const { data: usage } = useStorageUsage()
    const deleteMutation = useDeleteStorageConfig()
    const updateMutation = useUpdateStorageConfig()

    const [deleteConfirmId, setDeleteConfirmId] = useState<string | null>(null)
    const [deleteConfirmBucket, setDeleteConfirmBucket] = useState('')
    const [editConfig, setEditConfig] = useState<StorageConfig | null>(null)
    const [editBucket, setEditBucket] = useState('')
    const [editRegion, setEditRegion] = useState('')
    const [editEndpoint, setEditEndpoint] = useState('')
    const [editAccessKeyId, setEditAccessKeyId] = useState('')
    const [editSecretAccessKey, setEditSecretAccessKey] = useState('')
    const [editPathPrefix, setEditPathPrefix] = useState('')

    const openEdit = (config: StorageConfig) => {
        setEditConfig(config)
        setEditBucket(config.bucket)
        setEditRegion(config.region)
        setEditEndpoint(config.endpoint)
        setEditAccessKeyId('')
        setEditSecretAccessKey('')
        setEditPathPrefix(config.pathPrefix)
    }

    const handleUpdate = async (e: React.FormEvent) => {
        e.preventDefault()
        if (!editConfig) return
        try {
            await updateMutation.mutateAsync({
                id: editConfig.id,
                bucket: editBucket || undefined,
                region: editRegion || undefined,
                endpoint: editEndpoint || undefined,
                accessKeyId: editAccessKeyId || undefined,
                secretAccessKey: editSecretAccessKey || undefined,
                pathPrefix: editPathPrefix || undefined,
            })
            setEditConfig(null)
            toast.success('Storage configuration updated')
        } catch {
            toast.error('Failed to update storage configuration')
        }
    }

    const handleDelete = async (id: string) => {
        try {
            await deleteMutation.mutateAsync(id)
            setDeleteConfirmId(null)
            setDeleteConfirmBucket('')
            toast.success('Storage configuration deleted')
        } catch {
            toast.error('Failed to delete storage configuration')
        }
    }

    if (isLoading) {
        return (
            <SkelRows count={4} label="Loading storage configurations" lead="none" lines={1} meta trail="icon" flush className="es-rule-b" />
        )
    }

    const configCount = configs?.length ?? 0
    const bytesUsed = usage?.bytesUsed ? Number(usage.bytesUsed) : 0
    const objectCount = usage?.objectCount ?? 0

    if (configCount === 0) {
        return (
            <ListEmpty
                icon="heroicons:cloud-arrow-up"
                title="No storage configurations"
                action={onAdd ? <Button onClick={onAdd}>Add storage config</Button> : undefined}
            >
                Configure object storage backends (S3, GCS, R2, MinIO) for datasets, uploads, and artifacts.
            </ListEmpty>
        )
    }

    const providerSet = new Set((configs ?? []).map((c) => PROVIDER_LABELS[c.provider] ?? 'Unknown'))

    const configColumns: ColumnConfig<StorageConfig>[] = [
        {
            id: 'provider',
            header: 'Provider',
            width: 120,
            minWidth: 80,
            render: (config) => (
                <Badge variant="secondary">
                    {PROVIDER_LABELS[config.provider] ?? 'S3'}
                </Badge>
            ),
        },
        {
            id: 'bucket',
            header: 'Bucket',
            width: 180,
            minWidth: 120,
            render: (config) => (
                <span className="font-mono text-sm text-brand-main-50">{config.bucket}</span>
            ),
        },
        {
            id: 'region',
            header: 'Region',
            width: 120,
            minWidth: 80,
            render: (config) => (
                <span className="text-brand-main-300">{config.region || '-'}</span>
            ),
        },
        {
            id: 'endpoint',
            header: 'Endpoint',
            width: 200,
            minWidth: 100,
            render: (config) => (
                <span className="max-w-[200px] truncate text-sm text-brand-main-300">
                    {config.endpoint || '-'}
                </span>
            ),
        },
        {
            id: 'pathPrefix',
            header: 'Prefix',
            width: 140,
            minWidth: 80,
            render: (config) => (
                <span className="font-mono text-sm text-brand-main-300">{config.pathPrefix || '-'}</span>
            ),
        },
        {
            id: 'actions',
            header: '',
            width: 90,
            minWidth: 90,
            maxWidth: 90,
            resizable: false,
            render: (config) => {
                const policy = storageConfigActionPolicy(config.systemManaged)
                if (policy.label) {
                    return (
                        <Badge variant="secondary" className="text-brand-main-300">
                            {policy.label}
                        </Badge>
                    )
                }

                return (
                    <div className="flex items-center justify-end gap-1" data-row-actions>
                        {policy.canEdit && (
                            <QuietIconButton
                                label="Edit configuration"
                                icon={<Pencil className="size-3.5" />}
                                onClick={() => openEdit(config)}
                            />
                        )}
                        {policy.canDelete && (
                            <QuietIconButton
                                label="Delete configuration"
                                icon={<Trash2 className="size-3.5" />}
                                onClick={() => {
                                    setDeleteConfirmId(config.id)
                                    setDeleteConfirmBucket(config.bucket)
                                }}
                                disabled={deleteMutation.isPending}
                                className="hover:text-danger"
                            />
                        )}
                    </div>
                )
            },
        },
    ]

    return (
        <>
            <div className='px-4'>
                <h2 className="text-sm font-medium text-brand-main-50">Storage backends</h2>
                <p className="text-sm text-brand-main-200 mt-1">Configure storage backends for datasets, uploads, and artifacts.</p>
            </div>

            <div className="grid grid-cols-2 md:grid-cols-4 gap-3 px-4">
                <MetricCard label="Backends" value={String(configCount)} subtext={`${configCount} configured`} />
                <MetricCard label="Providers" value={String(providerSet.size)} subtext={Array.from(providerSet).join(', ') || '-'} />
                <MetricCard label="Objects" value={String(objectCount)} subtext="total stored" />
                <MetricCard label="Storage used" value={formatBytes(bytesUsed)} subtext="across all backends" />
            </div>

            <div className="flex-1 min-h-0 w-full h-full overflow-hidden flex flex-col">
                <ResponsiveTable
                    columns={configColumns}
                    data={configs ?? []}
                    enableResizing={true}
                    minTableWidth="100%"
                    emptyMessage="No configurations found."
                    rowKey={(c) => c.id}
                />
            </div>

            {/* Edit Configuration Sheet */}
            <Sheet
                open={editConfig !== null}
                onOpenChange={(open) => !open && setEditConfig(null)}
            >
                <SheetContent side="right" className="min-w-[480px]">
                    <SheetHeader>
                        <SheetTitle>Edit storage configuration</SheetTitle>
                    </SheetHeader>

                    {updateMutation.error && (
                        <div className="rounded-lg border border-danger-border bg-danger-surface p-3 text-sm text-danger mx-4">
                            {(updateMutation.error as Error).message}
                        </div>
                    )}

                    <SheetBody className='py-2'>
                        <SheetDescription className="mb-4 rounded-md border border-[var(--es-edge)] p-2 text-xs text-brand-main-300">
                            Update the configuration for{' '}
                            <strong className="font-medium text-brand-main-50">{editConfig?.bucket}</strong>.
                            Leave credential fields blank to keep existing values.
                        </SheetDescription>
                        <form onSubmit={handleUpdate} className="space-y-4">
                            <div className="space-y-2">
                                <Label className="text-brand-main-200">Bucket</Label>
                                <Input
                                    placeholder="my-bucket"
                                    value={editBucket}
                                    onChange={(e) => setEditBucket(e.target.value)}
                                   
                                />
                            </div>
                            <div className="grid grid-cols-2 gap-4">
                                <div className="space-y-2">
                                    <Label className="text-brand-main-200">Region</Label>
                                    <Input
                                        placeholder="us-east-1"
                                        value={editRegion}
                                        onChange={(e) => setEditRegion(e.target.value)}
                                       
                                    />
                                </div>
                                <div className="space-y-2">
                                    <Label className="text-brand-main-200">Endpoint</Label>
                                    <Input
                                        placeholder="https://s3.amazonaws.com"
                                        value={editEndpoint}
                                        onChange={(e) => setEditEndpoint(e.target.value)}
                                       
                                    />
                                </div>
                            </div>
                            <div className="grid grid-cols-2 gap-4">
                                <div className="space-y-2">
                                    <Label className="text-brand-main-200">Access key ID</Label>
                                    <Input
                                        placeholder="Leave blank to keep existing"
                                        value={editAccessKeyId}
                                        onChange={(e) => setEditAccessKeyId(e.target.value)}
                                       
                                    />
                                </div>
                                <div className="space-y-2">
                                    <Label className="text-brand-main-200">Secret access key</Label>
                                    <Input
                                        type="password"
                                        placeholder="Leave blank to keep existing"
                                        value={editSecretAccessKey}
                                        onChange={(e) => setEditSecretAccessKey(e.target.value)}
                                       
                                    />
                                </div>
                            </div>
                            <div className="space-y-2">
                                <Label className="text-brand-main-200">Path prefix (optional)</Label>
                                <Input
                                    placeholder="data/"
                                    value={editPathPrefix}
                                    onChange={(e) => setEditPathPrefix(e.target.value)}
                                   
                                />
                            </div>
                            <div className="flex justify-end gap-3 mt-6 border-t border-[var(--es-edge)] pt-4">
                                <Button type="button" variant="outline" onClick={() => setEditConfig(null)}>
                                    Cancel
                                </Button>
                                <Button type="submit" disabled={updateMutation.isPending}>
                                    {updateMutation.isPending ? 'Saving...' : 'Save changes'}
                                </Button>
                            </div>
                        </form>
                    </SheetBody>
                </SheetContent>
            </Sheet>

            {/* Delete Confirmation Sheet */}
            <Sheet
                open={deleteConfirmId !== null}
                onOpenChange={(open) => !open && setDeleteConfirmId(null)}
            >
                <SheetContent side="right" className="min-w-[400px]">
                    <SheetHeader>
                        <SheetTitle>Delete storage configuration</SheetTitle>
                        <SheetDescription className="mt-1 text-xs text-brand-main-300">
                            Are you sure you want to delete the storage configuration for bucket{' '}
                            <strong className="text-brand-main-100">{deleteConfirmBucket}</strong>?
                            This action cannot be undone.
                        </SheetDescription>
                    </SheetHeader>
                    <SheetBody>
                        <div className="flex justify-end gap-3 mt-6 border-t border-[var(--es-edge)] pt-4">
                            <Button
                                variant="outline"
                                onClick={() => setDeleteConfirmId(null)}
                                disabled={deleteMutation.isPending}
                            >
                                Cancel
                            </Button>
                            <Button
                                variant="destructive"
                                onClick={() => deleteConfirmId && handleDelete(deleteConfirmId)}
                                disabled={deleteMutation.isPending}
                            >
                                {deleteMutation.isPending ? 'Deleting...' : 'Delete'}
                            </Button>
                        </div>
                    </SheetBody>
                </SheetContent>
            </Sheet>
        </>
    )
}

// ─── Objects Tab ────────────────────────────────────────────────────

function ObjectsTab() {
    const [purposeFilter, setPurposeFilter] = useState<string>('all')
    const [currentPath, setCurrentPath] = useState<string[]>([])
    const { data: objects, isLoading } = useStorageObjects(purposeFilter === 'all' ? undefined : Number(purposeFilter) as ObjectPurpose)
    const { data: configs } = useStorageConfigs()
    const { data: usage } = useStorageUsage()
    const deleteMutation = useDeleteObject()
    const downloadObject = useDownloadObject()
    const syncMutation = useSyncObjects()

    const [deleteConfirmId, setDeleteConfirmId] = useState<string | null>(null)
    const [deleteConfirmName, setDeleteConfirmName] = useState('')

    const handleDelete = async (id: string) => {
        try {
            await deleteMutation.mutateAsync(id)
            setDeleteConfirmId(null)
            setDeleteConfirmName('')
            toast.success('Object deleted successfully')
        } catch {
            toast.error('Failed to delete object')
        }
    }

    const handleDownload = async (objectId: string) => {
        try {
            await downloadObject(objectId)
        } catch {
            toast.error('Failed to get download URL')
        }
    }

    const configMap = useMemo(() => {
        const map = new Map<string, StorageConfig>()
        for (const c of configs ?? []) map.set(c.id, c)
        return map
    }, [configs])

    const multipleConfigs = (configs?.length ?? 0) > 1

    const entries = useMemo(() => {
        const allObjects = objects ?? []
        if (allObjects.length === 0) return []

        if (multipleConfigs && currentPath.length === 0) {
            const bucketNames = new Set<string>()
            for (const obj of allObjects) {
                const cfg = configMap.get(obj.configId)
                if (cfg) bucketNames.add(cfg.bucket)
            }
            return Array.from(bucketNames)
                .sort()
                .map((name): DirEntry => ({ type: 'folder', name }))
        }

        let filteredObjects = allObjects
        let keyPath = currentPath

        if (multipleConfigs) {
            const bucketName = currentPath[0]
            filteredObjects = allObjects.filter((obj) => {
                const cfg = configMap.get(obj.configId)
                return cfg?.bucket === bucketName
            })
            keyPath = currentPath.slice(1)
        }

        return getEntriesForPath(filteredObjects, keyPath)
    }, [objects, currentPath, multipleConfigs, configMap])

    const columns: ColumnConfig<DirEntry>[] = [
        {
            id: 'name',
            header: 'Name',
            width: 280,
            minWidth: 180,
            render: (entry) => {
                if (entry.type === 'folder') {
                    return (
                        <Button
                            variant="transparent"
                            size="xs"
                            className="h-auto max-w-full justify-start gap-2 px-0 font-normal has-[>svg]:px-0"
                            onClick={() => setCurrentPath([...currentPath, entry.name])}
                        >
                            <Folder size={15} className="shrink-0 text-brand-main-400" />
                            <span className="truncate font-mono text-xs text-brand-main-50">{entry.name}</span>
                        </Button>
                    )
                }
                return (
                    <div className="flex items-center gap-2">
                        <File size={15} className="shrink-0 text-brand-main-400" />
                        <span className="truncate font-mono text-xs text-brand-main-50">{entry.name}</span>
                    </div>
                )
            },
        },
        {
            id: 'purpose',
            header: 'Purpose',
            width: 120,
            minWidth: 80,
            render: (entry) => {
                if (entry.type === 'folder') return null
                const purpose = entry.object.purpose ?? 0
                const label = PURPOSE_LABELS[purpose] || '-'
                return (
                    <span className={`rounded px-1.5 py-0.5 text-xs font-medium ${PURPOSE_BADGE}`}>
                        {label}
                    </span>
                )
            },
        },
        {
            id: 'contentType',
            header: 'Type',
            width: 140,
            minWidth: 100,
            render: (entry) => (
                <span className="truncate text-xs text-brand-main-100">
                    {entry.type === 'file' ? (entry.object.contentType || '-') : '-'}
                </span>
            ),
        },
        {
            id: 'size',
            header: 'Size',
            width: 100,
            minWidth: 70,
            render: (entry) => (
                <span className="text-xs text-brand-main-100">
                    {entry.type === 'file' && entry.object.sizeBytes ? formatBytes(entry.object.sizeBytes) : '-'}
                </span>
            ),
        },
        {
            id: 'createdAt',
            header: 'Created',
            width: 160,
            minWidth: 140,
            render: (entry) => (
                <span className="truncate text-xs text-brand-main-100">
                    {entry.type === 'file' && entry.object.createdAt ? formatTimestamp(entry.object.createdAt) : '-'}
                </span>
            ),
        },
        {
            id: 'actions',
            header: '',
            width: 80,
            minWidth: 80,
            maxWidth: 80,
            resizable: false,
            render: (entry) => {
                if (entry.type === 'folder') return null
                const obj = entry.object
                return (
                    <div className="flex items-center justify-center gap-1" data-row-actions>
                        <QuietIconButton label="Download" icon={<Download className="size-3.5" />} onClick={() => handleDownload(obj.id)} />
                        <QuietIconButton
                            label="Delete object"
                            icon={<Trash2 className="size-3.5" />}
                            className="hover:text-danger"
                            onClick={() => {
                                setDeleteConfirmId(obj.id)
                                setDeleteConfirmName(obj.filename || 'this object')
                            }}
                        />
                    </div>
                )
            },
        },
    ]

    if (isLoading) {
        return (
            <SkelRows count={6} label="Loading objects" lead="none" lines={1} meta trail="icon" flush className="es-rule-b" />
        )
    }

    const objectCount = objects?.length ?? 0
    const totalBytes = usage?.bytesUsed ? Number(usage.bytesUsed) : 0
    const purposeCounts: Record<string, number> = {}
    for (const obj of objects ?? []) {
        const p = PURPOSE_LABELS[obj.purpose ?? 0] || 'unknown'
        purposeCounts[p] = (purposeCounts[p] ?? 0) + 1
    }
    const uniquePurposes = Object.keys(purposeCounts).length

    return (
        <>
            <div className='px-4'>
                <h2 className="text-sm font-medium text-brand-main-50">Stored objects</h2>
                <p className="text-sm text-brand-main-200 mt-1">Files uploaded through datasets, evaluations, and the presigned upload API.</p>
            </div>

            <div className="grid grid-cols-2 md:grid-cols-4 gap-3 px-4">
                <MetricCard label="Total objects" value={String(objectCount)} subtext={purposeFilter !== 'all' ? `filtered by ${PURPOSE_LABELS[Number(purposeFilter)] ?? purposeFilter}` : 'across all purposes'} />
                <MetricCard label="Storage used" value={formatBytes(totalBytes)} subtext="total size" />
                <MetricCard label="Purposes" value={String(uniquePurposes)} subtext={Object.keys(purposeCounts).join(', ') || '-'} />
                <MetricCard label="Filtered" value={purposeFilter === 'all' ? 'All' : (PURPOSE_LABELS[Number(purposeFilter)] ?? purposeFilter)} subtext={purposeFilter === 'all' ? 'showing everything' : `${objectCount} matching`} />
            </div>

            <div className="flex items-center gap-3 px-4">
                <Select value={purposeFilter} onValueChange={setPurposeFilter}>
                    <SelectTrigger className="h-8 w-[180px] text-sm">
                        <SelectValue placeholder="Filter by purpose" />
                    </SelectTrigger>
                    <SelectContent>
                        <SelectItem value="all">All purposes</SelectItem>
                        <SelectItem value={String(ObjectPurpose.DATASET)}>Dataset</SelectItem>
                        <SelectItem value={String(ObjectPurpose.ARTIFACT)}>Artifact</SelectItem>
                        <SelectItem value={String(ObjectPurpose.UPLOAD)}>Upload</SelectItem>
                        <SelectItem value={String(ObjectPurpose.EVAL_RESULT)}>Eval result</SelectItem>
                    </SelectContent>
                </Select>
                <Button
                    variant="outline"
                    className="gap-1.5"
                    disabled={syncMutation.isPending}
                    onClick={() => {
                        syncMutation.mutate(undefined, {
                            onSuccess: (data) => {
                                if (data.synced > 0) {
                                    toast.success(`Synced ${data.synced} new object${data.synced === 1 ? '' : 's'} from bucket`)
                                } else {
                                    toast.info('Bucket is already in sync')
                                }
                            },
                            onError: () => {
                                toast.error('Failed to sync objects from bucket')
                            },
                        })
                    }}
                >
                    <Iconify.Icon icon="solar:refresh-bold" />
                    {syncMutation.isPending ? 'Syncing...' : 'Sync buckets'}
                </Button>
            </div>

            {/* Breadcrumb */}
            <nav aria-label="Folder path" className="flex flex-wrap items-center gap-1 px-4 text-sm">
                <Button
                    variant="transparent"
                    size="xs"
                    className={`px-1 text-sm ${currentPath.length === 0 ? 'font-medium text-brand-main-50' : 'font-normal text-brand-main-300'}`}
                    onClick={() => setCurrentPath([])}
                >
                    Objects
                </Button>
                {currentPath.map((segment, i) => (
                    <span key={i} className="flex items-center gap-1">
                        <ChevronRight size={14} className="text-brand-main-450" />
                        <Button
                            variant="transparent"
                            size="xs"
                            className={`px-1 text-sm ${i === currentPath.length - 1 ? 'font-medium text-brand-main-50' : 'font-normal text-brand-main-300'}`}
                            onClick={() => setCurrentPath(currentPath.slice(0, i + 1))}
                        >
                            {segment}
                        </Button>
                    </span>
                ))}
            </nav>

            {objectCount === 0 ? (
                purposeFilter !== 'all' ? (
                    <ListEmpty
                        icon="lucide:search"
                        title="No matching objects"
                        action={
                            <Button variant="outline" onClick={() => setPurposeFilter('all')}>
                                Show all purposes
                            </Button>
                        }
                    >
                        {`No objects with purpose "${PURPOSE_LABELS[Number(purposeFilter)] ?? purposeFilter}" found.`}
                    </ListEmpty>
                ) : (
                    <ListEmpty icon="heroicons:archive-box" title="No objects yet">
                        Objects appear here when uploaded through datasets, evaluations, or the presigned upload API.
                    </ListEmpty>
                )
            ) : entries.length === 0 ? (
                <ListEmpty icon="heroicons:folder-open" title="Empty folder">
                    This folder has no files or subfolders.
                </ListEmpty>
            ) : (
                <div className="flex-1 min-h-0 w-full h-full overflow-hidden flex flex-col">
                    <ResponsiveTable
                        columns={columns}
                        data={entries}
                        enableResizing={true}
                        minTableWidth="100%"
                        emptyMessage="No objects found."
                        rowKey={(entry) => entry.type === 'file' ? entry.object.id : `folder-${entry.name}`}
                        onRowClick={(entry) => {
                            if (entry.type === 'folder') {
                                setCurrentPath([...currentPath, entry.name])
                            }
                        }}
                    />
                </div>
            )}

            {/* Delete Confirmation Sheet */}
            <Sheet
                open={deleteConfirmId !== null}
                onOpenChange={(open) => !open && setDeleteConfirmId(null)}
            >
                <SheetContent side="right" className="min-w-[400px]">
                    <SheetHeader>
                        <SheetTitle>Delete Object</SheetTitle>
                        <SheetDescription className="mt-1 text-xs text-brand-main-300">
                            Are you sure you want to delete{' '}
                            <strong className="text-brand-main-100">{deleteConfirmName}</strong>?
                            This action cannot be undone.
                        </SheetDescription>
                    </SheetHeader>
                    <SheetBody>
                        <div className="flex justify-end gap-3 mt-6 border-t border-[var(--es-edge)] pt-4">
                            <Button
                                variant="outline"
                                onClick={() => setDeleteConfirmId(null)}
                                disabled={deleteMutation.isPending}
                            >
                                Cancel
                            </Button>
                            <Button
                                variant="destructive"
                                onClick={() => deleteConfirmId && handleDelete(deleteConfirmId)}
                                disabled={deleteMutation.isPending}
                            >
                                {deleteMutation.isPending ? 'Deleting...' : 'Delete'}
                            </Button>
                        </div>
                    </SheetBody>
                </SheetContent>
            </Sheet>
        </>
    )
}

// ─── Usage Tab ──────────────────────────────────────────────────────

function UsageTab() {
    const { data: usage, isLoading } = useStorageUsage()

    const bytesUsed = usage?.bytesUsed ? Number(usage.bytesUsed) : 0
    const bytesQuota = usage?.bytesQuota ? Number(usage.bytesQuota) : 0
    const usagePercent = bytesQuota > 0 ? (bytesUsed / bytesQuota) * 100 : 0

    if (isLoading) {
        return (
            <SkelRows count={3} label="Loading usage" lead="none" lines={2} flush className="es-rule-b" />
        )
    }

    return (
        <>
            <div className="px-4">
                <h2 className="text-sm font-medium text-brand-main-50">Current usage</h2>
                <p className="text-sm text-brand-main-200 mt-1">Storage consumption and quota limits.</p>
            </div>

            <div className="grid grid-cols-2 md:grid-cols-3 gap-3 px-4">
                <MetricCard label="Bytes used" value={formatBytes(bytesUsed)} subtext={bytesQuota > 0 ? `of ${formatBytes(bytesQuota)} quota` : 'no quota set'} />
                <MetricCard label="Quota" value={bytesQuota > 0 ? formatBytes(bytesQuota) : 'Unlimited'} subtext={bytesQuota > 0 ? `${Math.round(usagePercent)}% used` : 'no limit configured'} />
                <MetricCard label="Objects" value={String(usage?.objectCount ?? 0)} subtext="total stored objects" />
            </div>

            {bytesQuota > 0 && (
                <div className="es-raised mx-4 space-y-2 rounded-lg p-4">
                    <div className="flex justify-between text-sm">
                        <span className="text-brand-main-300">
                            {formatBytes(bytesUsed)} of {formatBytes(bytesQuota)} used
                        </span>
                        <span className="tabular-nums text-brand-main-300">{Math.round(usagePercent)}%</span>
                    </div>
                    <Progress value={usagePercent} className="h-2" />
                </div>
            )}

            {!usage && (
                <ListEmpty icon="lucide:hard-drive" title="No usage data">
                    Configure a storage backend to start tracking usage and quota consumption.
                </ListEmpty>
            )}
        </>
    )
}
