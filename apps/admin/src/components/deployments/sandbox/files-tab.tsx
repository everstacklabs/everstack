import { ListEmpty } from '@/components/layout/shell/list-empty'
import { FolderOpen } from 'lucide-react'
import { useCallback, useEffect, useRef, useState, type DragEvent, type FormEvent } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useBlocker } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { toast } from '@everstack/ui/components'
import { SkelBlock, SkelLine } from '@everstack/ui/rows'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { replayBlock } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import { useSandboxContext } from './sandbox-context'
import { isSandboxRunning } from './lifecycle'
import { CONSOLE_META, CONSOLE_SECONDARY, ConsoleConfirm, ConsolePanelHeader } from './console-panel'
import { FileEditor, preloadFileEditor } from './file-editor'
import {
    listSandboxFs,
    readSandboxText,
    uploadSandboxFile,
    downloadSandboxFile,
    mkdirSandboxFs,
    deleteSandboxFs,
    type SandboxFsEntry,
} from '@/server/sandbox'

const { Button, Input } = ui

// The console's files panel: browse the whole sandbox filesystem (it opens
// in /workspace), edit and save a text file, upload into the current folder,
// download and delete.
// Dotfiles (tool caches, config) stay out of the way until asked for.

const filesQueryKey = (sandboxId: string, path: string) =>
    ['sandbox', sandboxId, 'fs', path] as const

const HIDDEN_KEY = 'es.console.files.hidden'
const SKELETON_WIDTHS = ['w-24', 'w-36', 'w-20', 'w-32', 'w-28'] as const
const ROW = 'group/row relative flex h-7 items-center rounded-md text-[13px] transition-colors hover:bg-[var(--es-hover)] focus-within:bg-[var(--es-hover)]'
const ROW_MAIN = 'flex h-full min-w-0 flex-1 items-center gap-1.5 rounded-md pr-1 pl-2 text-left outline-none focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]'
const CRUMB = 'rounded-sm outline-none transition-colors hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]'

function formatSize(size?: number): string {
    if (size === undefined || size === null) return ''
    if (size < 1024) return `${size} B`
    if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`
    if (size < 1024 * 1024 * 1024) return `${(size / (1024 * 1024)).toFixed(1)} MB`
    return `${(size / (1024 * 1024 * 1024)).toFixed(2)} GB`
}

function entryIsDir(e: SandboxFsEntry): boolean {
    return Boolean(e.is_dir ?? e.isDir)
}

const SAVE_KEY = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘S' : 'Ctrl+S'

const join = (dir: string, name: string) => `${dir === '/' ? '' : dir}/${name}`

function readShowHidden(): boolean {
    try {
        return localStorage.getItem(HIDDEN_KEY) === '1'
    } catch {
        return false
    }
}

export function FilesTab({ initialPath = '/workspace', onClose }: { initialPath?: string; onClose: () => void }) {
    const { instances, activeSandboxId } = useSandboxContext()
    const inst = instances.find((i) => i.id === activeSandboxId)
    const running = inst ? isSandboxRunning(inst) : false
    useEffect(preloadFileEditor, [])

    const [path, setPath] = useState(initialPath)
    const [selected, selectFile] = useState<SandboxFsEntry>()
    const [showHidden, setShowHidden] = useState(readShowHidden)
    const [naming, setNaming] = useState(false)
    const [deleting, setDeleting] = useState<SandboxFsEntry>()
    const [deletePending, setDeletePending] = useState(false)
    const [dropping, setDropping] = useState(false)
    // Unsaved edits to the open file; undefined until the first keystroke.
    const [draft, setDraft] = useState<string>()
    const [saving, setSaving] = useState(false)
    // Monaco's ⌘S and the panel's can both fire for one key press.
    const savingRef = useRef(false)
    const [conflict, setConflict] = useState(false)
    const [leaving, setLeaving] = useState<() => void>()
    const previewKey = ['sandbox-file-content', activeSandboxId, path, selected?.name] as const
    const preview = useQuery({
        queryKey: previewKey,
        enabled: !!selected && !!activeSandboxId && running,
        queryFn: ({ signal }) => readSandboxText(activeSandboxId!, join(path, selected!.name), selected!.size, signal),
        retry: false,
        gcTime: 0,
        // The loaded text is the baseline edits are compared against; a
        // background refetch would move it and hide a change made in the sandbox.
        staleTime: Infinity,
        refetchOnWindowFocus: false,
        refetchOnReconnect: false,
    })
    const queryClient = useQueryClient()
    const fileInputRef = useRef<HTMLInputElement>(null)
    const [busy, setBusy] = useState(false)

    const { data, isLoading, isFetching, error, refetch } = useQuery({
        queryKey: activeSandboxId ? filesQueryKey(activeSandboxId, path) : ['sandbox-fs-idle'],
        queryFn: () => listSandboxFs(activeSandboxId!, path),
        enabled: Boolean(activeSandboxId) && running,
        staleTime: 5_000,
    })

    const invalidate = useCallback(() => {
        if (activeSandboxId) {
            queryClient.invalidateQueries({ queryKey: filesQueryKey(activeSandboxId, path) })
        }
    }, [queryClient, activeSandboxId, path])

    const dirty = draft !== undefined && preview.data !== undefined && !preview.error && draft !== preview.data
    const dirtyRef = useRef(dirty)
    dirtyRef.current = dirty

    // Leaving through the app (another panel, sandbox or page, browser Back)
    // or closing the tab asks too.
    const blocker = useBlocker({
        shouldBlockFn: () => dirtyRef.current,
        enableBeforeUnload: () => dirtyRef.current,
        withResolver: true,
    })

    // Anything that would close the open file asks first when it has edits.
    const guard = (leave: () => void) => (dirty ? setLeaving(() => leave) : leave())

    const closeFile = useCallback(() => {
        selectFile(undefined)
        setDraft(undefined)
    }, [])

    const open = useCallback((next: string) => {
        selectFile(undefined)
        setDraft(undefined)
        setNaming(false)
        setPath(next)
    }, [])

    const save = async (overwrite = false) => {
        if (!activeSandboxId || !selected || !dirty || savingRef.current || draft === undefined) return
        const full = join(path, selected.name)
        savingRef.current = true
        setSaving(true)
        try {
            if (!overwrite) {
                // Something in the sandbox may have written the file since it
                // was opened; don't silently replace that.
                // A file that can no longer be read (deleted, grown, binary)
                // counts as changed too.
                const current = await readSandboxText(activeSandboxId, full, undefined, new AbortController().signal).catch(() => null)
                if (current !== preview.data) {
                    setConflict(true)
                    return
                }
            }
            const sent = draft
            const body = new Blob([sent])
            await uploadSandboxFile(activeSandboxId, full, body)
            queryClient.setQueryData(previewKey, sent)
            selectFile({ ...selected, size: body.size })
            // Typing during the save keeps those edits, now unsaved against
            // the text that was written.
            setDraft((current) => (current === sent ? undefined : current))
            setConflict(false)
            invalidate()
            toast.success(`Saved ${selected.name}`)
        } catch (e) {
            toast.error(`Save failed: ${(e as Error).message}`)
        } finally {
            savingRef.current = false
            setSaving(false)
        }
    }

    const toggleHidden = useCallback(() => {
        setShowHidden((current) => {
            try {
                localStorage.setItem(HIDDEN_KEY, current ? '0' : '1')
            } catch {
                // Not persisted; the choice still holds for this visit.
            }
            return !current
        })
    }, [])

    const handleUpload = useCallback(
        async (files: FileList | null) => {
            if (!files || files.length === 0 || !activeSandboxId) return
            setBusy(true)
            try {
                for (const file of Array.from(files)) {
                    await uploadSandboxFile(activeSandboxId, join(path, file.name), file)
                }
                toast.success(files.length === 1 ? `Uploaded ${files[0].name}` : `Uploaded ${files.length} files`)
                invalidate()
            } catch (e) {
                toast.error(`Upload failed: ${(e as Error).message}`)
            } finally {
                setBusy(false)
                if (fileInputRef.current) fileInputRef.current.value = ''
            }
        },
        [activeSandboxId, path, invalidate],
    )

    const handleDownload = useCallback(
        async (entry: SandboxFsEntry) => {
            if (!activeSandboxId) return
            try {
                const blob = await downloadSandboxFile(activeSandboxId, join(path, entry.name))
                const url = URL.createObjectURL(blob)
                const a = document.createElement('a')
                a.href = url
                a.download = entry.name
                a.click()
                URL.revokeObjectURL(url)
            } catch (e) {
                toast.error(`Download failed: ${(e as Error).message}`)
            }
        },
        [activeSandboxId, path],
    )

    const confirmDelete = useCallback(async () => {
        if (!activeSandboxId || !deleting) return
        setDeletePending(true)
        try {
            await deleteSandboxFs(activeSandboxId, join(path, deleting.name), entryIsDir(deleting))
            toast.success(`Deleted ${deleting.name}`)
            if (selected?.name === deleting.name) closeFile()
            invalidate()
            setDeleting(undefined)
        } catch (e) {
            // The server's own sentence, as it wrote it (for example a refused system file).
            toast.error((e as Error).message)
        } finally {
            setDeletePending(false)
        }
    }, [activeSandboxId, deleting, path, selected, invalidate, closeFile])

    const createFolder = useCallback(
        async (event: FormEvent<HTMLFormElement>) => {
            event.preventDefault()
            const name = String(new FormData(event.currentTarget).get('folder') ?? '').trim()
            if (!activeSandboxId || !name) return setNaming(false)
            try {
                await mkdirSandboxFs(activeSandboxId, join(path, name))
                setNaming(false)
                invalidate()
            } catch (e) {
                toast.error(`Create folder failed: ${(e as Error).message}`)
            }
        },
        [activeSandboxId, path, invalidate],
    )

    const onDrop = (event: DragEvent<HTMLElement>) => {
        event.preventDefault()
        setDropping(false)
        void handleUpload(event.dataTransfer.files)
    }

    const segments = path.split('/').filter(Boolean)
    const all = [...(data?.files ?? [])].sort((a, b) => {
        if (entryIsDir(a) !== entryIsDir(b)) return entryIsDir(a) ? -1 : 1
        return a.name.localeCompare(b.name)
    })
    const hiddenCount = all.filter((entry) => entry.name.startsWith('.')).length
    const entries = showHidden ? all : all.filter((entry) => !entry.name.startsWith('.'))
    const ready = Boolean(activeSandboxId) && running

    return (
        <section
            {...replayBlock}
            className={cn('flex h-full min-h-0 flex-col', dropping && 'shadow-[inset_0_0_0_1px_var(--es-focus)]')}
            onDragOver={(event) => { if (ready) { event.preventDefault(); setDropping(true) } }}
            onDragLeave={() => setDropping(false)}
            onDrop={onDrop}
            onKeyDown={(event) => {
                // ⌘S / Ctrl+S anywhere in the panel saves, never the browser's "Save page".
                if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 's' && selected) {
                    event.preventDefault()
                    void save()
                }
            }}
        >
            <ConsolePanelHeader title="Files" onClose={() => guard(onClose)}>
                {ready && <>
                    <QuietIconButton
                        label={showHidden ? 'Hide hidden files' : 'Show hidden files'}
                        pressed={showHidden}
                        icon={<Iconify.Icon icon={showHidden ? 'lucide:eye' : 'lucide:eye-off'} className="size-4" />}
                        onClick={toggleHidden}
                    />
                    <QuietIconButton
                        label="Refresh"
                        icon={<Iconify.Icon icon="lucide:rotate-cw" className={cn('size-4', isFetching && 'motion-safe:animate-spin')} />}
                        onClick={() => refetch()}
                    />
                    <QuietIconButton
                        label="New folder"
                        icon={<Iconify.Icon icon="lucide:folder-plus" className="size-4" />}
                        onClick={() => guard(() => { closeFile(); setNaming(true) })}
                    />
                    <QuietIconButton
                        label="Upload files"
                        disabled={busy}
                        icon={<Iconify.Icon icon="lucide:upload" className="size-4" />}
                        onClick={() => fileInputRef.current?.click()}
                    />
                    <span aria-hidden className="mx-1 h-4 w-px shrink-0 bg-[var(--es-edge-strong)]" />
                </>}
                <input ref={fileInputRef} type="file" multiple className="hidden" onChange={(e) => handleUpload(e.target.files)} />
            </ConsolePanelHeader>

            {!ready ? (
                <p className={cn('px-4 py-3 text-[13px]', CONSOLE_SECONDARY)}>Start the sandbox to browse its files.</p>
            ) : <>
                {/* The whole path, wrapping instead of truncating: the current folder is always readable. */}
                <nav aria-label="Folder path" className={cn('flex shrink-0 flex-wrap items-center gap-x-1 gap-y-0.5 px-4 pt-3 pb-2 font-mono text-xs', CONSOLE_META)}>
                    {/* The filesystem root, so /etc, /usr and the rest are one click away. */}
                    <button
                        type="button"
                        aria-label="Filesystem root"
                        title="Filesystem root"
                        onClick={() => guard(() => open('/'))}
                        className={cn(CRUMB, 'flex items-center gap-1', segments.length === 0 && !selected && 'text-brand-main-50')}
                    >
                        <Iconify.Icon icon="lucide:hard-drive" className="size-3.5" />
                        {segments.length === 0 && <span>root</span>}
                    </button>
                    {segments.map((seg, i) => (
                        <span key={i} className="flex min-w-0 items-center gap-1">
                            <span aria-hidden>/</span>
                            <button
                                type="button"
                                onClick={() => guard(() => open('/' + segments.slice(0, i + 1).join('/')))}
                                className={cn(CRUMB, 'break-all text-left', i === segments.length - 1 && !selected && 'text-brand-main-50')}
                            >
                                {seg}
                            </button>
                        </span>
                    ))}
                    {selected && (
                        <span className="flex min-w-0 items-center gap-1">
                            <span aria-hidden>/</span>
                            <span className="break-all text-brand-main-50">{selected.name}</span>
                        </span>
                    )}
                </nav>

                {selected ? (
                    <div className="flex min-h-0 flex-1 flex-col">
                        <div className="flex shrink-0 items-center gap-0.5 px-2 pb-1">
                            <button type="button" onClick={() => guard(closeFile)} className={cn(ROW_MAIN, 'h-7 flex-none text-[13px] hover:bg-[var(--es-hover)] hover:text-brand-main-50', CONSOLE_SECONDARY)}>
                                <Iconify.Icon icon="lucide:arrow-left" className="size-4 shrink-0" />
                                Back
                            </button>
                            <span className="flex-1" />
                            {dirty ? (
                                <>
                                    <QuietIconButton label="Discard changes" disabled={saving} icon={<Iconify.Icon icon="lucide:undo-2" className="size-4" />} onClick={() => setDraft(undefined)} />
                                    <Button size="sm" className="mx-1 h-7 gap-1.5 px-2.5 text-xs" disabled={saving} onClick={() => void save()}>
                                        {saving ? 'Saving…' : 'Save'}
                                        {!saving && <kbd className="font-sans text-[11px] opacity-60">{SAVE_KEY}</kbd>}
                                    </Button>
                                </>
                            ) : (
                                <span className={cn('px-1 text-xs tabular-nums', CONSOLE_META)}>{formatSize(selected.size)}</span>
                            )}
                            <QuietIconButton label="Download" icon={<Iconify.Icon icon="lucide:download" className="size-4" />} onClick={() => handleDownload(selected)} />
                            {!selected.protected && <QuietIconButton label="Delete" icon={<Iconify.Icon icon="lucide:trash-2" className="size-4" />} onClick={() => setDeleting(selected)} />}
                        </div>
                        {preview.isPending ? (
                            <div role="status" aria-label="Reading file" className="space-y-2.5 px-4 py-3">
                                {SKELETON_WIDTHS.map((w, i) => <SkelLine key={i} className={cn('h-2', w)} />)}
                            </div>
                        ) : preview.error ? (
                            <p role="status" className={cn('px-4 py-3 text-[13px]', CONSOLE_SECONDARY)}>{preview.error.message}</p>
                        ) : (
                            <FileEditor
                                sandboxId={activeSandboxId!}
                                path={join(path, selected.name)}
                                value={draft ?? preview.data ?? ''}
                                onChange={setDraft}
                                onSave={() => void save()}
                            />
                        )}
                    </div>
                ) : (
                    <div className="scrollbar-macos min-h-0 flex-1 overflow-y-auto px-2 pb-2">
                        {isLoading ? (
                            <div role="status" aria-label="Loading files" className="flex flex-col gap-0.5">
                                {SKELETON_WIDTHS.map((w, i) => (
                                    <div key={i} className="flex h-7 items-center gap-1.5 px-2">
                                        <SkelBlock className="size-4 shrink-0 rounded-sm" />
                                        <SkelLine className={cn('h-2', w)} />
                                    </div>
                                ))}
                            </div>
                        ) : error ? (
                            <div className="space-y-3 px-2 py-2">
                                <p className="text-[13px] text-danger">This folder could not be loaded. {(error as Error).message}</p>
                                <Button variant="outline" size="sm" onClick={() => refetch()}>Try again</Button>
                            </div>
                        ) : (
                            <ul className="flex flex-col gap-0.5">
                                {naming && (
                                    <li>
                                        <form onSubmit={createFolder} className="flex h-7 items-center gap-1.5 pl-2">
                                            <Iconify.Icon icon="lucide:folder" className={cn('size-4 shrink-0', CONSOLE_META)} />
                                            <Input
                                                name="folder"
                                                autoFocus
                                                aria-label="Folder name"
                                                placeholder="Folder name"
                                                className="h-7 flex-1 px-2 text-[13px]"
                                                onKeyDown={(e) => { if (e.key === 'Escape') setNaming(false) }}
                                                onBlur={(e) => { if (!e.currentTarget.value.trim()) setNaming(false) }}
                                            />
                                        </form>
                                    </li>
                                )}
                                {entries.map((entry) => {
                                    const dir = entryIsDir(entry)
                                    return (
                                        <li key={entry.name} className={ROW}>
                                            <button
                                                type="button"
                                                onClick={() => (dir ? open(join(path, entry.name)) : selectFile(entry))}
                                                className={cn(ROW_MAIN, 'group-hover/row:text-brand-main-50', CONSOLE_SECONDARY)}
                                            >
                                                <Iconify.Icon icon={dir ? 'lucide:folder' : 'lucide:file'} className={cn('size-4 shrink-0', CONSOLE_META)} />
                                                <span className="truncate">{entry.name}</span>
                                            </button>
                                            <span className="relative flex h-full w-14 shrink-0 items-center justify-end pr-0.5">
                                                <span className={cn('pr-1.5 text-xs tabular-nums transition-opacity group-focus-within/row:opacity-0 group-hover/row:opacity-0', CONSOLE_META)}>
                                                    {dir ? '' : formatSize(entry.size)}
                                                </span>
                                                {/* Row actions stay in the tab order and appear on hover or focus. */}
                                                <span className="absolute inset-y-0 right-0.5 flex items-center opacity-0 transition-opacity group-focus-within/row:opacity-100 group-hover/row:opacity-100">
                                                    {!dir && <QuietIconButton label="Download" className="size-6" icon={<Iconify.Icon icon="lucide:download" className="size-3.5" />} onClick={() => handleDownload(entry)} />}
                                                    {/* The server flags system paths it will not delete; those rows offer no delete at all. */}
                                                    {!entry.protected && <QuietIconButton label="Delete" className="size-6" icon={<Iconify.Icon icon="lucide:trash-2" className="size-3.5" />} onClick={() => setDeleting(entry)} />}
                                                </span>
                                            </span>
                                        </li>
                                    )
                                })}
                            </ul>
                        )}
                        {!isLoading && !error && entries.length === 0 && !naming && (
                            <ListEmpty compact icon={FolderOpen} title={all.length === 0 ? 'Empty folder' : 'No visible files'}>
                                {all.length === 0 ? 'Drop files here or use Upload to add files.' : 'Show hidden files to see the contents of this folder.'}
                            </ListEmpty>
                        )}
                        {!isLoading && !error && !showHidden && hiddenCount > 0 && (
                            <p className={cn('flex items-center gap-1.5 px-2 py-1.5 text-xs', CONSOLE_META)}>
                                {hiddenCount === 1 ? '1 hidden item' : `${hiddenCount} hidden items`}
                                <button type="button" onClick={toggleHidden} className={cn(CRUMB, 'text-brand-main-200 light:text-brand-main-400')}>Show</button>
                            </p>
                        )}
                    </div>
                )}
            </>}

            <ConsoleConfirm
                open={!!leaving || blocker.status === 'blocked'}
                title="Discard your changes?"
                description={selected ? `${selected.name} has edits that aren’t saved. Leaving now throws them away.` : ''}
                confirmLabel="Discard"
                onConfirm={() => {
                    if (blocker.status === 'blocked') {
                        dirtyRef.current = false
                        blocker.proceed()
                        return
                    }
                    const leave = leaving
                    setLeaving(undefined)
                    setDraft(undefined)
                    leave?.()
                }}
                onCancel={() => {
                    if (blocker.status === 'blocked') blocker.reset()
                    setLeaving(undefined)
                }}
            />
            <ConsoleConfirm
                open={conflict}
                title="This file changed in the sandbox"
                description={selected ? `Something in the sandbox wrote ${selected.name} after you opened it. Saving replaces that version with yours.` : ''}
                confirmLabel="Save mine"
                pending={saving}
                onConfirm={() => void save(true)}
                onCancel={() => setConflict(false)}
            />
            <ConsoleConfirm
                open={!!deleting}
                title={deleting && entryIsDir(deleting) ? 'Delete this folder?' : 'Delete this file?'}
                description={deleting ? `${join(path, deleting.name)}${entryIsDir(deleting) ? ' and everything in it' : ''} will be removed from the sandbox. This cannot be undone.` : ''}
                confirmLabel="Delete"
                pending={deletePending}
                onConfirm={confirmDelete}
                onCancel={() => setDeleting(undefined)}
            />
        </section>
    )
}
