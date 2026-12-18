import { useHostingRedesign } from '@/lib/hosting-redesign'
import { useQuery } from '@tanstack/react-query'
import { hostingCapabilitiesQuery, useHostingIdentity } from '@/hooks/use-hosting-capabilities'
import { bucketAccess } from '@/server/hosting-policy'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
import { RelativeTime } from '@everstack/admin-core'
import { ListError } from '@/components/layout/shell/list-error'
import { useEffect, useMemo, useRef, useState } from 'react'
import { createFileRoute, useLocation } from '@tanstack/react-router'
import { ChevronRight, RefreshCw, Upload, Database, FolderOpen, Files as FilesIcon } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import { RuleIcon, SkelBlock, SkelLine } from '@everstack/ui/rows'
import { usePermissions } from '@/hooks/auth'
import {
    useStorageConfigs,
    useStoragePages,
    useStorageUsage,
    useDeleteStorageConfig,
    useDeleteObject,
    useDownloadObject,
    useSyncObjects,
} from '@/hooks/settings/use-storage'
import { useFileUpload } from '@/hooks/storage/use-file-upload'
import { ObjectPurpose, type StorageConfig, type StorageObject } from '@/server/storage'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews } from '@/components/layout/shell/page-views'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PrimaryAction, QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { replayMask } from '@/lib/replay-privacy'
import { storageConfigActionPolicy } from './-storage-config-view-model'
import { BucketSheet, providerNames } from './-bucket-sheet'
import { byPurpose, formatBytes, storageEntries, uniqueFiles, visibleKey } from './-files'

const {
    Dialog,
    DialogContent,
    DialogTitle,
    DialogDescription,
    Input,
    Select,
    SelectTrigger,
    SelectValue,
    SelectContent,
    SelectItem,
} = ui
export const Route = createFileRoute('/storage/overview')({ component: StoragePage })
const purposes: Record<number, string> = {
    [ObjectPurpose.DATASET]: 'Dataset',
    [ObjectPurpose.ARTIFACT]: 'Artifact',
    [ObjectPurpose.UPLOAD]: 'Upload',
    [ObjectPurpose.EVAL_RESULT]: 'Eval result',
    [ObjectPurpose.VOICE_AUDIO]: 'Voice audio',
}
const purposeName = (id: number) => purposes[id] ?? 'Other'
const row = 'flex items-center gap-3 border-b border-[var(--es-edge)] min-h-[49px] px-4 py-1.5 text-sm text-brand-main-50'
const sub = 'block truncate text-xs font-normal text-brand-main-400'
const link = 'text-xs text-brand-main-200 hover:text-brand-main-50 hover:underline'
function fileCount(count: number, partial = false) {
    return count.toLocaleString() + (partial ? ' loaded ' : ' ') + (count === 1 ? 'file' : 'files')
}

type Tab = 'buckets' | 'files' | 'usage'
type Removal = { kind: 'bucket'; item: StorageConfig } | { kind: 'file'; item: StorageObject }

function StorageRowsLoading({ label }: { label: string }) {
    return (
        <div role="status" aria-label={label}>
            {['w-32', 'w-24', 'w-40'].map((width) => (
                <div key={width} className={row}>
                    <SkelBlock className="size-8 shrink-0 rounded-lg" />
                    <div className="min-w-0 flex-1 space-y-2">
                        <SkelLine className={width + ' max-w-full'} />
                        <SkelLine className="h-2 w-44 max-w-full opacity-60" />
                    </div>
                    <SkelLine className="hidden w-12 sm:block" />
                    <SkelBlock className="size-5 shrink-0" />
                </div>
            ))}
        </div>
    )
}

function StoragePage() {
    return useHostingRedesign() ? <LinkedStorage /> : <Storage />
}

function LinkedStorage() {
    const hash = useLocation({ select: (location) => location.hash })
    return <Storage hash={hash} />
}

// Observe the console's existing access decision. The shared quota includes
// project storage, but those files have their own authorized listing.
function ProjectBucketUsageNote() {
    const key = useHostingIdentity()
    const caps = useQuery({ ...hostingCapabilitiesQuery(key), enabled: false })
    return key?.[2] && caps.isSuccess && bucketAccess(caps.data).read
        ? <span className={sub}>Includes project buckets</span> : null
}

function Storage({ hash }: { hash?: string }) {
    const { can } = usePermissions()
    const manage = can('storage:manage')
    const write = can('storage:write')
    const [tab, setTab] = useState<Tab>('buckets')
    const [editing, setEditing] = useState<StorageConfig | 'new' | null>(null)
    const [removal, setRemoval] = useState<Removal | null>(null)
    const [bucket, setBucket] = useState('')
    const [path, setPath] = useState<string[]>([])
    const [search, setSearch] = useState('')
    const [purpose, setPurpose] = useState<number | undefined>()
    const [detail, setDetail] = useState('')
    const input = useRef<HTMLInputElement>(null)
    const configs = useStorageConfigs()
    const usage = useStorageUsage()
    const pages = useStoragePages(tab !== 'buckets', tab === 'files' ? purpose : undefined)
    const removeBucket = useDeleteStorageConfig()
    const removeFile = useDeleteObject()
    const sync = useSyncObjects()
    const download = useDownloadObject()
    const { upload, isUploading } = useFileUpload()
    const files = useMemo(() => uniqueFiles(pages.data?.pages ?? []), [pages.data])
    const entries = useMemo(() => storageEntries(files, bucket, path, search), [files, bucket, path, search])
    const groups = useMemo(() => byPurpose(files), [files])
    const buckets = configs.data ?? []
    const selectedBucket = useRef<HTMLDivElement>(null)
    useEffect(() => {
        if (tab === 'buckets' && configs.isSuccess) selectedBucket.current?.scrollIntoView({ block: 'center' })
    }, [hash, tab, configs.isSuccess])
    const bucketName = (id: string) => buckets.find((c) => c.id === id)?.bucket || 'Unknown bucket'
    const browse = (id = '', filter?: number) => {
        setBucket(id)
        setPurpose(filter)
        setPath([])
        setSearch('')
        setDetail('')
        setTab('files')
    }
    const openBucket = () => setEditing('new')
    const remove = removal?.kind === 'bucket' ? removeBucket : removeFile
    const confirm = async () => {
        if (!removal || remove.isPending) return
        try {
            if (removal.kind === 'bucket') {
                if (!manage || removal.item.systemManaged) return
                await removeBucket.mutateAsync(removal.item.id)
                if (bucket === removal.item.id) {
                    setBucket('')
                    setPath([])
                }
                toast.success('Bucket disconnected')
            } else {
                if (!write) return
                await removeFile.mutateAsync(removal.item.id)
                setDetail('')
                toast.success('File deleted')
            }
            setRemoval(null)
        } catch {
            /* The confirmation stays open for another attempt. */
        }
    }
    const quota = usage.data?.bytesQuota ?? 0n
    const used = usage.data?.bytesUsed ?? 0n
    const partial = pages.hasNextPage || pages.isFetchNextPageError
    const noConfig = configs.isSuccess && !buckets.length
    const uploadFile = async (file: File) => {
        if (!write || isUploading) return
        try {
            await upload(file, ObjectPurpose.UPLOAD)
            browse('', ObjectPurpose.UPLOAD)
            toast.success('Uploaded to default storage')
        } catch {
            toast.error('Upload failed. Check your storage connection and try again.')
        }
    }
    const loadMore = partial && (
        <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3 text-xs text-brand-main-300">
            <span>
                {pages.isFetchNextPageError
                    ? 'Could not load more files.'
                    : 'Showing the first ' + fileCount(files.length) + '. Folders and totals may be incomplete.'}
            </span>
            <Button size="sm" variant="outline" disabled={pages.isFetching} onClick={() => void pages.fetchNextPage()}>
                {pages.isFetchingNextPage ? 'Loading…' : pages.isFetchNextPageError ? 'Try again' : 'Load more files'}
            </Button>
        </div>
    )
    return (
        <div className="flex min-h-0 flex-1 flex-col">
            <PageToolbar>
                <PageViews<Tab>
                    label="Storage views"
                    value={tab}
                    onChange={setTab}
                    tabs={[
                        { key: 'buckets', label: 'Buckets', count: configs.data?.length },
                        { key: 'files', label: 'Files' },
                        { key: 'usage', label: 'Usage' },
                    ]}
                />
            </PageToolbar>
            <PageTabsTrailing>
                <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
                    {tab === 'buckets' && manage && (
                        <PrimaryAction compact label="Connect bucket" className="h-7" onClick={openBucket} />
                    )}
                    {tab === 'files' && write && !noConfig && (
                        <PrimaryAction compact
                            label="Upload to default storage"
                            className="h-7"
                            disabled={isUploading}
                            icon={<Upload className="size-3.5" />}
                            onClick={() => input.current?.click()}
                        >
                            {isUploading ? 'Uploading…' : 'Upload'}
                        </PrimaryAction>
                    )}
                </div>
            </PageTabsTrailing>
            <input
                ref={input}
                hidden
                type="file"
                onChange={(e) => {
                    const file = e.target.files?.[0]
                    e.target.value = ''
                    if (file) void uploadFile(file)
                }}
            />
            <div className="min-h-0 flex-1 overflow-auto" {...replayMask}>
                {tab !== 'files' && !(tab === 'buckets' && noConfig && usage.data?.objectCount === 0) && (
                    <div className="space-y-3 border-b border-[var(--es-edge)] px-4 py-5">
                        {usage.isLoading ? (
                            <div role="status" aria-label="Loading usage" className="space-y-3">
                                <div className="flex h-10 items-center justify-between gap-3">
                                    <div className="min-w-0 space-y-2">
                                        <SkelLine className="h-3 w-36 max-w-full" />
                                        <SkelLine className="w-48 max-w-full opacity-60" />
                                    </div>
                                    <SkelBlock className="h-8 w-24 shrink-0" />
                                </div>
                                <SkelLine className="h-2 w-full opacity-60" />
                            </div>
                        ) : usage.isError ? (
                            <Retry label="Couldn't load storage usage" error={usage.error} retry={usage.refetch} />
                        ) : (
                            usage.data && (
                                <>
                                    <div className="flex items-center justify-between gap-3">
                                        <div>
                                            <h2 className="text-base font-medium text-brand-main-50">
                                                {formatBytes(used)}
                                                {quota > 0n ? ' of ' + formatBytes(quota) : ''} used
                                            </h2>
                                            <span className={sub}>
                                                {fileCount(usage.data.objectCount)}
                                                {quota > 0n
                                                    ? used > quota
                                                        ? ' · ' + formatBytes(used - quota) + ' over quota'
                                                        : ' · ' + formatBytes(quota - used) + ' available'
                                                    : ' · No quota reported'}
                                            </span>
                                            {hash !== undefined && <ProjectBucketUsageNote />}
                                        </div>
                                        <Button
                                            variant="outline"
                                            size="sm"
                                            onClick={() => (tab === 'buckets' ? setTab('usage') : browse())}
                                        >
                                            {tab === 'buckets' ? 'View usage' : 'Browse files'}
                                        </Button>
                                    </div>
                                    {quota > 0n && (
                                        <div className="h-2 overflow-hidden rounded-full bg-[var(--es-press)]">
                                            <div
                                                className="h-full rounded-full bg-brand-main-50"
                                                style={{
                                                    width: Math.min(100, (Number(used) / Number(quota)) * 100) + '%',
                                                }}
                                            />
                                        </div>
                                    )}
                                </>
                            )
                        )}
                    </div>
                )}
                {tab !== 'usage' && configs.isError && <Retry label="Couldn't load buckets" error={configs.error} retry={configs.refetch} />}
                {tab === 'buckets' && (
                    <>
                        {configs.isLoading && <StorageRowsLoading label="Loading buckets" />}
                        {noConfig && (
                            <ListEmpty
                                title="Connect your first bucket"
                                icon={Database}
                            >
                                Store datasets, uploads and agent artifacts in your own storage.
                            </ListEmpty>
                        )}
                        {buckets.map((config) => {
                            const policy = storageConfigActionPolicy(config.systemManaged)
                            const selected = hash === `bucket-${config.id}`
                            return (
                                <div
                                    key={config.id}
                                    id={hash === undefined ? undefined : `bucket-${config.id}`}
                                    ref={selected ? selectedBucket : undefined}
                                    aria-current={selected ? 'location' : undefined}
                                    className={row + ' aria-[current=location]:bg-[var(--es-press)]'}
                                >
                                    <RuleIcon icon="lucide:database" />
                                    <button className="min-w-0 flex-1 text-left" onClick={() => browse(config.id)}>
                                        <span className="block truncate font-medium">
                                            {config.bucket || providerNames[config.provider]}
                                        </span>
                                        <span className={sub + ' max-sm:whitespace-normal max-sm:break-all'}>
                                            {[
                                                providerNames[config.provider],
                                                config.region,
                                                config.pathPrefix,
                                                policy.label,
                                                config.isDefault ? 'Default' : '',
                                                !config.enabled ? 'Disabled' : '',
                                            ]
                                                .filter(Boolean)
                                                .join(' · ')}
                                        </span>
                                    </button>
                                    <button className={link + ' hidden sm:block'} onClick={() => browse(config.id)}>
                                        Browse →
                                    </button>
                                    {manage && (policy.canEdit || policy.canDelete) && (
                                        <RowMenu label="Bucket actions">
                                            {policy.canEdit && <RowMenuItem icon="lucide:pencil" label="Edit" onSelect={() => setEditing(config)} />}
                                            {policy.canDelete && <RowMenuItem icon="lucide:trash-2" label="Disconnect" danger onSelect={() => {
                                                removeBucket.reset()
                                                setRemoval({ kind: 'bucket', item: config })
                                            }} />}
                                        </RowMenu>
                                    )}
                                </div>
                            )
                        })}
                    </>
                )}
                {tab === 'files' && (
                    <>
                        <div className="flex flex-wrap items-center gap-2 border-b border-[var(--es-edge)] px-4 py-3">
                            <Select
                                value={bucket || 'all'}
                                onValueChange={(v) => {
                                    if (v) browse(v === 'all' ? '' : v, purpose)
                                }}
                            >
                                <SelectTrigger aria-label="Bucket" className="h-8 max-w-56">
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="all">All buckets</SelectItem>
                                    {buckets.map((b) => (
                                        <SelectItem key={b.id} value={b.id}>
                                            {bucketName(b.id)}
                                        </SelectItem>
                                    ))}
                                    {bucket && !buckets.some((b) => b.id === bucket) && (
                                        <SelectItem value={bucket}>Unknown bucket</SelectItem>
                                    )}
                                </SelectContent>
                            </Select>
                            <Select
                                value={String(purpose ?? 'all')}
                                onValueChange={(v) => {
                                    if (v) browse(bucket, v === 'all' ? undefined : Number(v))
                                }}
                            >
                                <SelectTrigger aria-label="File purpose" className="h-8 w-40">
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="all">All purposes</SelectItem>
                                    {Object.entries(purposes).map(([id, name]) => (
                                        <SelectItem key={id} value={id}>
                                            {name}
                                        </SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                            <Input
                                type="search"
                                aria-label="Search files"
                                placeholder="Search loaded files…"
                                className="h-8 min-w-40 flex-1 md:ml-auto md:max-w-64"
                                value={search}
                                onChange={(e) => setSearch(e.target.value)}
                            />
                            {manage && !noConfig && (
                                <QuietIconButton
                                    label="Sync storage"
                                    disabled={sync.isPending}
                                    icon={<RefreshCw className="size-3.5" />}
                                    onClick={() =>
                                        sync.mutate(bucket || undefined, {
                                            onSuccess: (r) => toast.success('Synced ' + r.synced + ' files'),
                                            onError: () => toast.error('Could not sync storage'),
                                        })
                                    }
                                />
                            )}
                        </div>
                        {write && !noConfig && (
                            <p className="px-4 pt-2 text-xs text-brand-main-300">
                                Uploads go to default storage, regardless of the current folder.
                            </p>
                        )}
                        <div className="flex flex-wrap items-center gap-1.5 px-4 py-3 text-xs text-brand-main-200">
                            <button className={link} onClick={() => browse('', purpose)}>
                                All buckets
                            </button>
                            {bucket && (
                                <>
                                    <ChevronRight className="size-3" />
                                    <button className={link} onClick={() => browse(bucket, purpose)}>
                                        {bucketName(bucket)}
                                    </button>
                                </>
                            )}
                            {path.map((segment, i) => (
                                <span key={i} className="flex min-w-0 items-center gap-1.5">
                                    <ChevronRight className="size-3" />
                                    <button
                                        className="truncate hover:underline"
                                        onClick={() => {
                                            setPath(path.slice(0, i + 1))
                                            setSearch('')
                                        }}
                                    >
                                        {segment || '/'}
                                    </button>
                                </span>
                            ))}
                        </div>
                        {entries.map((entry) =>
                            entry.kind === 'folder' ? (
                                <button
                                    key={entry.id}
                                    className={row + ' w-full text-left hover:bg-[var(--es-hover)]'}
                                    onClick={() => {
                                        setBucket(entry.configId)
                                        setPath([...path, entry.name])
                                        setDetail('')
                                    }}
                                >
                                    <RuleIcon icon="lucide:folder" className="text-brand-main-300" />
                                    <span className="min-w-0 flex-1 truncate">
                                        {entry.name || '/'}
                                        <span className={sub}>
                                            {!bucket && bucketName(entry.configId) + ' · '}
                                            {fileCount(entry.count, partial)}
                                        </span>
                                    </span>
                                    <span className="text-xs tabular-nums text-brand-main-300">
                                        {formatBytes(entry.bytes)}
                                    </span>
                                    <ChevronRight className="size-4" />
                                </button>
                            ) : (
                                <div key={entry.id}>
                                    <div className={row}>
                                        <RuleIcon icon="lucide:file" />
                                        <button
                                            className="min-w-0 flex-1 text-left"
                                            aria-expanded={detail === entry.id}
                                            onClick={() => setDetail(detail === entry.id ? '' : entry.id)}
                                        >
                                            <span className="block truncate">{entry.name}</span>
                                            <span className={sub}>
                                                {[
                                                    !bucket && bucketName(entry.configId),
                                                    purposeName(entry.file.purpose),
                                                ]
                                                    .filter(Boolean)
                                                    .join(' · ')}
                                                {entry.file.createdAt && <> · <RelativeTime value={entry.file.createdAt} /></>}
                                            </span>
                                        </button>
                                        <span className="text-xs tabular-nums text-brand-main-300">
                                            {formatBytes(entry.file.sizeBytes)}
                                        </span>
                                        <RowMenu label="File actions">
                                            <RowMenuItem icon="lucide:download" label="Download" onSelect={() => {
                                                void download(entry.id).catch(() => toast.error('Could not download file'))
                                            }} />
                                            {write && <RowMenuItem icon="lucide:trash-2" label="Delete" danger onSelect={() => {
                                                removeFile.reset()
                                                setRemoval({ kind: 'file', item: entry.file })
                                            }} />}
                                        </RowMenu>
                                    </div>
                                    {detail === entry.id && (
                                        <div className="space-y-1 bg-[var(--es-hover)] px-4 py-3 text-xs break-all text-brand-main-200">
                                            <p>
                                                {entry.file.contentType || 'Unknown file type'} ·{' '}
                                                {bucketName(entry.configId)}
                                            </p>
                                            <p className="font-mono">{visibleKey(entry.file.key)}</p>
                                            {entry.file.checksumSha256 && <p>SHA-256 · {entry.file.checksumSha256}</p>}
                                        </div>
                                    )}
                                </div>
                            ),
                        )}
                        {pages.isSuccess && !entries.length && (
                            <ListEmpty
                                icon={FolderOpen}
                                title={
                                    partial
                                        ? 'No matches in loaded files'
                                        : search || purpose || path.length
                                          ? 'No matching files'
                                          : 'No files here'
                                }
                                action={
                                    search || purpose || path.length ? (
                                        <Button variant="outline" onClick={() => browse(bucket)}>
                                            Clear filters
                                        </Button>
                                    ) : noConfig && manage ? (
                                        <Button onClick={openBucket}>Connect bucket</Button>
                                    ) : undefined
                                }
                            />
                        )}
                    </>
                )}
                {tab === 'usage' && (
                    <>
                        <h3 className="px-4 pt-4 pb-2 text-sm font-medium text-brand-main-100">
                            {partial ? 'Loaded files by purpose' : 'Files by purpose'}
                        </h3>
                        {groups.map(([id, group]) => (
                            <div key={id} className={row}>
                                <RuleIcon icon="lucide:files" />
                                <div className="flex-1">
                                    {purposeName(id)}
                                    <span className={sub}>{fileCount(group.count)}</span>
                                </div>
                                <span className="text-xs tabular-nums text-brand-main-200">
                                    {formatBytes(group.bytes)}
                                </span>
                                {!!purposes[id] && (
                                    <button className={link} onClick={() => browse('', id)}>
                                        Browse →
                                    </button>
                                )}
                            </div>
                        ))}
                        {pages.isSuccess && !groups.length && (
                            <ListEmpty icon={FilesIcon} title="No files to break down" />
                        )}
                    </>
                )}
                {tab !== 'buckets' && (
                    <>
                        {pages.isLoading && <StorageRowsLoading label="Loading files" />}
                        {pages.isError && !pages.isFetchNextPageError && (
                            <Retry label="Couldn't load files" error={pages.error} retry={pages.refetch} />
                        )}
                        {loadMore}
                    </>
                )}
            </div>
            {editing && manage && (
                <BucketSheet config={editing === 'new' ? undefined : editing} close={() => setEditing(null)} />
            )}
            {removal && (
                <Dialog
                    open
                    onOpenChange={(open) => {
                        if (!open && !remove.isPending) setRemoval(null)
                    }}
                >
                    <DialogContent {...replayMask}>
                        <DialogTitle>{removal.kind === 'bucket' ? 'Disconnect bucket?' : 'Delete file?'}</DialogTitle>
                        <DialogDescription className="break-words">
                            {removal.kind === 'bucket'
                                ? 'Disconnect ' +
                                  removal.item.bucket +
                                  ' from Everstack? Files using this connection may become inaccessible.'
                                : 'Permanently delete ' +
                                  visibleKey(removal.item.key) +
                                  ' from ' +
                                  bucketName(removal.item.configId) +
                                  '?'}
                        </DialogDescription>
                        {remove.isError && (
                            <p role="alert" className="text-sm text-danger">
                                Could not complete the request. Check your access and try again.
                            </p>
                        )}
                        <div className="flex justify-end gap-2">
                            <Button variant="outline" disabled={remove.isPending} onClick={() => setRemoval(null)}>
                                Cancel
                            </Button>
                            <Button variant="destructive" disabled={remove.isPending} onClick={confirm}>
                                {removal.kind === 'bucket' ? 'Disconnect' : 'Delete file'}
                            </Button>
                        </div>
                    </DialogContent>
                </Dialog>
            )}
        </div>
    )
}

function Retry({ label, error, retry }: { label: string; error: unknown; retry: () => unknown }) {
    return <ListError title={label} error={error} onRetry={retry} />
}
