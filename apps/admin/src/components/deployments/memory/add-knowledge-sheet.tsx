import { useRef, useState, type DragEvent } from 'react'
import { ui } from '@everstack/ui'
import { FileText, Upload, X } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { useAddDocuments } from '@/hooks/deployments/use-memory'
import { replayMask } from '@/lib/replay-privacy'
import type { NewDocument } from '@/server/memory'
import { joinNames, plural } from './memory-health'
import { ErrorBand, Field, MemorySheet } from './memory-parts'
import { passageEstimate, readKnowledgeFiles } from './knowledge-files'

const { Button, Input, Textarea, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, toast } = ui

const CHUNK_SIZES = [256, 512, 1024, 2048]

type Pending = NewDocument & { key: string; error?: string }

/**
 * Add knowledge: paste a passage or drop .txt and .md files. Each document
 * is its own AddDocuments call, because the gateway stores a document before
 * embedding it and stops at the first failure; one call per document lets a
 * failure be retried without sending the others twice.
 */
export function AddKnowledgeSheet({
    collectionName,
    readers,
    open,
    onOpenChange,
}: {
    collectionName: string
    /** Agents that search this collection before every reply. */
    readers: string[]
    open: boolean
    onOpenChange: (open: boolean) => void
}) {
    const add = useAddDocuments()
    const [source, setSource] = useState('')
    const [content, setContent] = useState('')
    const [files, setFiles] = useState<Pending[]>([])
    const [refused, setRefused] = useState<string[]>([])
    const [chunkSize, setChunkSize] = useState(512)
    const [showChunk, setShowChunk] = useState(false)
    const [dragging, setDragging] = useState(false)
    const [pasteError, setPasteError] = useState<string>()
    const [saving, setSaving] = useState(false)
    const [lastAdded, setLastAdded] = useState(0)
    const fileInput = useRef<HTMLInputElement>(null)

    const reset = () => {
        setSource('')
        setContent('')
        setFiles([])
        setRefused([])
        setPasteError(undefined)
        setShowChunk(false)
        setChunkSize(512)
    }
    const close = (next: boolean) => {
        if (saving) return
        if (!next) reset()
        onOpenChange(next)
    }

    const takeFiles = async (list: FileList | null) => {
        if (!list || list.length === 0) return
        const { documents, refused: no } = await readKnowledgeFiles(Array.from(list))
        setFiles((prev) => [...prev, ...documents.map((d, i) => ({ ...d, key: `${d.source}:${Date.now()}:${i}` }))])
        setRefused(no)
    }

    const onDrop = (e: DragEvent) => {
        e.preventDefault()
        setDragging(false)
        void takeFiles(e.dataTransfer.files)
    }

    const pasted = content.trim()
    const total = files.length + (pasted ? 1 : 0)
    const failed = files.filter((f) => f.error).length + (pasteError ? 1 : 0)

    const save = async () => {
        if (total === 0 || saving) return
        setSaving(true)
        let ok = 0
        let firstError: string | undefined
        const nextFiles: Pending[] = []
        for (const file of files) {
            try {
                await add.mutateAsync({ collectionName, documents: [{ source: file.source, content: file.content }], chunkSize })
                ok++
            } catch (err) {
                const error = err instanceof Error ? err.message : 'Could not add this file'
                firstError ??= error
                nextFiles.push({ ...file, error })
            }
        }
        let nextPasteError: string | undefined
        if (pasted) {
            try {
                await add.mutateAsync({ collectionName, documents: [{ source: source.trim(), content: pasted }], chunkSize })
                ok++
            } catch (err) {
                nextPasteError = err instanceof Error ? err.message : 'Could not add this text'
                firstError ??= nextPasteError
            }
        }
        setSaving(false)
        setLastAdded(ok)
        setFiles(nextFiles)
        setPasteError(nextPasteError)
        if (!nextPasteError) {
            setSource('')
            setContent('')
        }
        if (!firstError) {
            toast.success(`Added ${plural(ok, 'document')}`)
            reset()
            onOpenChange(false)
        } else if (ok > 0) {
            toast.success(`Added ${plural(ok, 'document')}`)
        }
    }

    const estimate = passageEstimate(content, chunkSize)
    const note =
        readers.length > 0 ? (
            <span {...replayMask}>
                {joinNames(readers)} {readers.length === 1 ? 'reads' : 'read'} {collectionName}. The next reply can use this.
            </span>
        ) : (
            <span {...replayMask}>No agent reads {collectionName} yet. Attach it to an agent to use it in replies.</span>
        )

    return (
        <MemorySheet
            open={open}
            onOpenChange={close}
            title={<span {...replayMask}>Add knowledge to {collectionName}</span>}
            note={note}
            actions={
                <>
                    <Button variant="transparent" onClick={() => close(false)} disabled={saving}>
                        Cancel
                    </Button>
                    <Button onClick={() => void save()} disabled={total === 0 || saving}>
                        {saving ? 'Adding...' : failed > 0 ? 'Try again' : total > 1 ? `Add ${total} documents` : 'Add document'}
                    </Button>
                </>
            }
        >
            <div className="space-y-5">
                <button
                    type="button"
                    onClick={() => fileInput.current?.click()}
                    onDragOver={(e) => {
                        e.preventDefault()
                        setDragging(true)
                    }}
                    onDragLeave={() => setDragging(false)}
                    onDrop={onDrop}
                    className={cn(
                        'flex w-full items-center justify-center gap-2 rounded-lg border border-dashed border-[var(--es-edge-strong)] px-4 py-5 text-[13px] text-brand-main-200 transition-colors hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] focus-visible:outline-none',
                        dragging && 'bg-[var(--es-hover)] ring-1 ring-inset ring-[var(--es-edge-strong)]',
                    )}
                >
                    <Upload className="size-4 text-brand-main-400" aria-hidden />
                    Drop .txt or .md files here. Each file becomes one document.
                </button>
                <input
                    ref={fileInput}
                    type="file"
                    multiple
                    accept=".txt,.md,.markdown,text/plain,text/markdown"
                    className="hidden"
                    onChange={(e) => {
                        void takeFiles(e.target.files)
                        e.target.value = ''
                    }}
                />

                {refused.length > 0 && (
                    <p className="text-xs text-warning" {...replayMask}>
                        Not added: {refused.join('; ')}.
                    </p>
                )}

                {files.length > 0 && (
                    <ul className="divide-y divide-[var(--es-edge)] rounded-lg shadow-[inset_0_0_0_0.5px_var(--es-edge)]">
                        {files.map((f) => (
                            <li key={f.key} className="flex items-start gap-2.5 px-3 py-2">
                                <FileText className="mt-0.5 size-3.5 shrink-0 text-brand-main-400" aria-hidden />
                                <div className="min-w-0 flex-1" {...replayMask}>
                                    <p className="truncate font-mono text-xs text-brand-main-100">{f.source}</p>
                                    <p className={cn('text-xs', f.error ? 'text-danger' : 'text-brand-main-400')}>
                                        {f.error ?? `${f.content.length.toLocaleString()} characters`}
                                    </p>
                                </div>
                                <button
                                    type="button"
                                    aria-label="Remove file"
                                    disabled={saving}
                                    onClick={() => setFiles((prev) => prev.filter((p) => p.key !== f.key))}
                                    className="grid size-6 shrink-0 place-items-center rounded text-brand-main-400 hover:bg-[var(--es-hover)] hover:text-brand-main-50"
                                >
                                    <X className="size-3.5" aria-hidden />
                                </button>
                            </li>
                        ))}
                    </ul>
                )}

                <Field
                    label="Where it comes from"
                    htmlFor="knowledge-source"
                    hint="Shown next to every passage that comes back, so you can trace an answer to its source."
                >
                    <Input
                        id="knowledge-source"
                        value={source}
                        onChange={(e) => setSource(e.target.value)}
                        placeholder="pricing/plans.md"
                        className="font-mono text-xs"
                        {...replayMask}
                    />
                </Field>

                <Field label="What to remember" htmlFor="knowledge-content">
                    <Textarea
                        id="knowledge-content"
                        value={content}
                        onChange={(e) => {
                            setContent(e.target.value)
                            setPasteError(undefined)
                        }}
                        placeholder="Paste the text an agent should be able to find."
                        className="min-h-48 text-[13px] leading-5"
                        {...replayMask}
                    />
                    <div className="flex flex-wrap items-center gap-x-1.5 gap-y-1 text-xs text-brand-main-400">
                        <span>
                            {pasted
                                ? `About ${content.trim().length.toLocaleString()} characters, stored as about ${plural(estimate, 'passage')} of up to ${chunkSize}.`
                                : `Long text is split into passages of up to ${chunkSize} characters.`}
                        </span>
                        {!showChunk && (
                            <button
                                type="button"
                                onClick={() => setShowChunk(true)}
                                className="text-brand-main-100 underline decoration-dashed decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50"
                            >
                                Change passage size
                            </button>
                        )}
                    </div>
                    {showChunk && (
                        <div className="flex items-center gap-2 pt-1">
                            <span className="text-xs text-brand-main-200">Passage size</span>
                            <Select value={String(chunkSize)} onValueChange={(v) => setChunkSize(Number(v))}>
                                <SelectTrigger aria-label="Passage size" className="h-7 w-32 text-xs">
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                    {CHUNK_SIZES.map((n) => (
                                        <SelectItem key={n} value={String(n)} className="text-xs">
                                            {n} characters
                                        </SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                        </div>
                    )}
                </Field>

                {failed > 0 && (
                    <ErrorBand title={`${plural(failed, 'document')} did not save`}>
                        {pasteError ?? files.find((f) => f.error)?.error} {lastAdded > 0 ? 'The others were added. ' : ''}Try again sends only what failed.
                    </ErrorBand>
                )}
            </div>
        </MemorySheet>
    )
}
