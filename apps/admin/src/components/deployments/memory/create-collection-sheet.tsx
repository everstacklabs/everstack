import { useEffect, useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { ChevronRight } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { usePermissions } from '@/hooks/auth'
import { useCollectionLink, useCreateCollection } from '@/hooks/deployments/use-memory'
import { replayMask } from '@/lib/replay-privacy'
import type { MemoryCollection } from '@/server/memory'
import { AgentChecklist } from './agent-links'
import { attachNote, plural, type AgentLike } from './memory-health'
import { ErrorBand, Field, MemorySheet } from './memory-parts'

const { Button, Input, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, toast } = ui

const METRICS = [
    { value: 'cosine', label: 'Cosine' },
    { value: 'euclidean', label: 'Euclidean' },
    { value: 'dot_product', label: 'Dot product' },
]

/**
 * Create a collection, optionally attached to agents. Creating it and each
 * attachment are separate writes: if an attachment fails, the collection
 * stays created and the sheet offers to try that agent again.
 */
export function CreateCollectionSheet({
    open,
    onOpenChange,
    agents,
}: {
    open: boolean
    onOpenChange: (open: boolean) => void
    /** Agents the collection can be attached to; undefined while unknown. */
    agents: AgentLike[] | undefined
}) {
    const navigate = useNavigate()
    const canEditAgents = usePermissions().can('resource:edit')
    const create = useCreateCollection()
    const link = useCollectionLink()

    const [name, setName] = useState('')
    const [description, setDescription] = useState('')
    const [ticked, setTicked] = useState<string[]>([])
    const [showSettings, setShowSettings] = useState(false)
    const [embeddingModel, setEmbeddingModel] = useState('')
    const [embeddingDimension, setEmbeddingDimension] = useState('')
    const [metric, setMetric] = useState('cosine')
    const [busy, setBusy] = useState(false)
    const [createError, setCreateError] = useState<string>()
    const [created, setCreated] = useState<MemoryCollection>()
    const [linkErrors, setLinkErrors] = useState<Record<string, string>>({})

    useEffect(() => {
        if (open) return
        const t = setTimeout(() => {
            setName('')
            setDescription('')
            setTicked([])
            setShowSettings(false)
            setEmbeddingModel('')
            setEmbeddingDimension('')
            setMetric('cosine')
            setCreateError(undefined)
            setCreated(undefined)
            setLinkErrors({})
        }, 400)
        return () => clearTimeout(t)
    }, [open])

    const openCollection = (collectionName: string) => {
        onOpenChange(false)
        navigate({ to: '/deployments/memory/$collectionName', params: { collectionName } })
    }

    const attach = async (collection: MemoryCollection, agentIds: string[]) => {
        const errors: Record<string, string> = {}
        for (const agentId of agentIds) {
            try {
                await link.mutateAsync({ agentId, collectionId: collection.id, linked: true })
            } catch (err) {
                errors[agentId] = err instanceof Error ? err.message : 'Could not attach'
            }
        }
        setLinkErrors(errors)
        return Object.keys(errors).length === 0
    }

    const submit = async () => {
        if (busy) return
        setBusy(true)
        try {
            if (created) {
                // Only the attachments that failed are left to do.
                if (await attach(created, Object.keys(linkErrors))) {
                    toast.success('Collection attached')
                    openCollection(created.name)
                }
                return
            }
            const trimmed = name.trim()
            if (!trimmed) {
                setCreateError('Give the collection a name.')
                return
            }
            const dimension = Number(embeddingDimension)
            let collection: MemoryCollection
            try {
                collection = await create.mutateAsync({
                    name: trimmed,
                    description: description.trim() || undefined,
                    distanceMetric: metric,
                    embeddingModel: embeddingModel.trim() || undefined,
                    embeddingDimension: Number.isFinite(dimension) && dimension > 0 ? Math.trunc(dimension) : undefined,
                })
            } catch (err) {
                setCreateError(err instanceof Error ? err.message : 'Could not create the collection')
                return
            }
            setCreateError(undefined)
            setCreated(collection)
            const wantLinks = canEditAgents ? ticked : []
            if (await attach(collection, wantLinks)) {
                toast.success('Collection created')
                openCollection(collection.name)
            }
        } finally {
            setBusy(false)
        }
    }

    const failedLinks = Object.keys(linkErrors).length
    const locked = busy || !!created
    const pickable = canEditAgents && agents && agents.length > 0

    return (
        <MemorySheet
            open={open}
            onOpenChange={(next) => !busy && onOpenChange(next)}
            title="Create collection"
            note={created ? undefined : 'Next, add a document.'}
            actions={
                created ? (
                    <>
                        <Button variant="transparent" onClick={() => openCollection(created.name)} disabled={busy}>
                            Open collection
                        </Button>
                        <Button onClick={() => void submit()} disabled={busy}>
                            {busy ? 'Attaching...' : 'Try again'}
                        </Button>
                    </>
                ) : (
                    <>
                        <Button variant="transparent" onClick={() => onOpenChange(false)} disabled={busy}>
                            Cancel
                        </Button>
                        <Button onClick={() => void submit()} disabled={busy || !name.trim()}>
                            {busy ? 'Creating...' : 'Create collection'}
                        </Button>
                    </>
                )
            }
        >
            <div className="space-y-5">
                {created && failedLinks > 0 && (
                    <ErrorBand title={`Created, but ${plural(failedLinks, 'agent')} ${failedLinks === 1 ? 'was' : 'were'} not attached`}>
                        <span {...replayMask}>{created.name}</span> exists and keeps everything. Try again attaches only the
                        agents that failed, or open the collection and attach later.
                    </ErrorBand>
                )}
                {createError && <ErrorBand title="The collection was not created">{createError}</ErrorBand>}

                <Field label="Collection name" htmlFor="collection-name" hint="Use this name when searching from the API.">
                    <Input
                        id="collection-name"
                        value={name}
                        disabled={locked}
                        onChange={(e) => {
                            setName(e.target.value)
                            setCreateError(undefined)
                        }}
                        onKeyDown={(e) => {
                            if (e.key === 'Enter') void submit()
                        }}
                        placeholder="product-docs"
                        className="font-mono text-xs"
                        autoFocus
                        {...replayMask}
                    />
                </Field>

                <Field label="Description (optional)" htmlFor="collection-description">
                    <Input
                        id="collection-description"
                        value={description}
                        disabled={locked}
                        onChange={(e) => setDescription(e.target.value)}
                        placeholder="What it holds, so people can tell collections apart"
                        {...replayMask}
                    />
                </Field>

                {pickable && (
                    <section className="border-t border-[var(--es-edge)] pt-4">
                        <h3 className="text-[13px] font-medium text-brand-main-50">Connect to agents</h3>
                        <p className="mt-0.5 text-xs text-brand-main-400">Optional. You can also attach this collection after testing it.</p>
                        <div className="mt-2">
                            <AgentChecklist
                                disabled={locked}
                                onToggle={(id, checked) => setTicked((t) => (checked ? [...t, id] : t.filter((x) => x !== id)))}
                                items={agents.map((a) => ({
                                    id: a.id,
                                    name: a.name || a.id,
                                    checked: ticked.includes(a.id),
                                    note: ticked.includes(a.id) ? attachNote(a.config) : undefined,
                                    error: linkErrors[a.id],
                                }))}
                            />
                        </div>
                    </section>
                )}

                <section className="border-t border-[var(--es-edge)] pt-4">
                    <button
                        type="button"
                        onClick={() => setShowSettings((s) => !s)}
                        aria-expanded={showSettings}
                        className="flex items-center gap-1.5 text-[13px] font-medium text-brand-main-50"
                    >
                        <ChevronRight className={cn('size-3.5 text-brand-main-400 transition-transform', showSettings && 'rotate-90')} aria-hidden />
                        Search settings
                    </button>
                    {!showSettings && (
                        <p className="mt-1 text-xs text-brand-main-200">
                            {embeddingModel.trim() || 'Gateway embedding model'} · {METRICS.find((m) => m.value === metric)?.label} similarity
                        </p>
                    )}
                    {showSettings && (
                        <div className="mt-3 space-y-4">
                            <Field label="Embedding model" htmlFor="collection-model" hint="Leave blank to use the gateway's default embedding model.">
                                <Input
                                    id="collection-model"
                                    value={embeddingModel}
                                    disabled={locked}
                                    onChange={(e) => setEmbeddingModel(e.target.value)}
                                    placeholder="text-embedding-3-small"
                                    className="font-mono text-xs"
                                />
                            </Field>
                            <Field label="Dimensions" htmlFor="collection-dimension" hint="Leave blank for the model's own size.">
                                <Input
                                    id="collection-dimension"
                                    inputMode="numeric"
                                    value={embeddingDimension}
                                    disabled={locked}
                                    onChange={(e) => setEmbeddingDimension(e.target.value.replace(/[^0-9]/g, ''))}
                                    placeholder="1536"
                                    className="font-mono text-xs"
                                />
                            </Field>
                            <Field label="Similarity">
                                <Select value={metric} onValueChange={setMetric} disabled={locked}>
                                    <SelectTrigger aria-label="Similarity" className="h-8 w-48 text-xs">
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent>
                                        {METRICS.map((m) => (
                                            <SelectItem key={m.value} value={m.value} className="text-xs">
                                                {m.label}
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            </Field>
                        </div>
                    )}
                    <p className="mt-2 text-xs text-brand-main-400">The model and dimensions are fixed once you create the collection.</p>
                </section>
            </div>
        </MemorySheet>
    )
}
