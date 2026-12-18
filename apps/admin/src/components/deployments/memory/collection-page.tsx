/**
 * One collection: ask it a question on the left, what it is and who reads
 * it on the right. The question is a preview of this collection, not of an
 * agent: the console embeds with the collection's model, agents with their
 * own, so an agent can get different passages.
 */
import { useMemo, useState, type ReactNode } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { SkelBlock, SkelLine } from '@everstack/ui/rows'
import {
  ArrowUpRight,
  Bot,
  ChevronRight,
  Link2,
  Plus,
  Search,
  Trash2,
  Unlink,
  Library,
} from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { OverflowMenu } from '@/components/layout/shell/toolbar-controls'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { usePermissions } from '@/hooks/auth'
import { useAgents } from '@/hooks/deployments/use-agents'
import { useCollection, useCollections, useQueryCollection } from '@/hooks/deployments/use-memory'
import { replayMask } from '@/lib/replay-privacy'
import { isMemoryTurnedOff, MemoryServiceError, queryCollection, type MemoryCollection, type MemorySearchResult } from '@/server/memory'
import { useSession } from '@/hooks/auth/use-auth'
import { AddKnowledgeSheet } from './add-knowledge-sheet'
import { AttachDialog, useRemoveLink } from './agent-links'
import { DeleteCollectionDialog } from './delete-collection-dialog'
import { buildMemoryHealth, formatScore, joinNames, plural, previewVerdict, readAgentMemory, WEAK_SCORE, type AgentRef } from './memory-health'
import { MemoryOff } from './memory-off'
import { ErrorBand, formatDate, GroupLabel, writtenAgo } from './memory-parts'

const { Button, Input, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = ui

const ACTION = 'h-7 gap-1.5 px-2.5 text-xs'

export function CollectionPage({ collectionName }: { collectionName: string }) {
    const navigate = useNavigate()
    const collection = useCollection(collectionName)
    const agents = useAgents({ includeHidden: true })
    const canEditAgents = usePermissions().can('resource:edit')
    const [adding, setAdding] = useState(false)
    const [attaching, setAttaching] = useState(false)
    const [deleting, setDeleting] = useState(false)

    const c = collection.data
    const links = useMemo(() => {
        if (!c || !agents.data) return undefined
        return buildMemoryHealth([c], agents.data).byId.get(c.id)
    }, [c, agents.data])
    const linkedBy = links?.linkedBy ?? []

    const toolbar = (
        <PageToolbar>
            <p className="min-w-0 flex-1 truncate px-1 text-[13px] text-brand-main-200 max-md:hidden">
                {c && (
                    <>
                        <strong className="font-medium text-brand-main-50" {...replayMask}>
                            {c.name}
                        </strong>{' '}
                        holds {plural(c.documentCount, 'document')}.{' '}
                        {links &&
                            (linkedBy.length === 0 ? (
                                'No agent is linked to it.'
                            ) : (
                                <>
                                    <strong className="font-medium text-brand-main-50" {...replayMask}>
                                        {joinNames(linkedBy.map((a) => a.name))}
                                    </strong>{' '}
                                    {linkedBy.length === 1 ? 'is' : 'are'} linked to it.
                                </>
                            ))}
                    </>
                )}
            </p>
            <span className="ml-auto md:hidden" />
            {c && (
                <Button variant="outline" className={ACTION} onClick={() => setAdding(true)}>
                    <Plus className="size-3.5" aria-hidden />
                    Add knowledge
                </Button>
            )}
            {c && (
                <OverflowMenu
                    label="More collection actions"
                    actions={[
                        ...(canEditAgents && agents.data
                            ? [{ key: 'attach', label: 'Attach to an agent', icon: <Link2 />, onSelect: () => setAttaching(true) }]
                            : []),
                        { key: 'delete', label: 'Delete collection', icon: <Trash2 />, onSelect: () => setDeleting(true) },
                    ]}
                />
            )}
        </PageToolbar>
    )

    let body: ReactNode
    if (isMemoryTurnedOff(collection.error)) {
        body = <MemoryOff onCheckAgain={() => void collection.refetch()} checking={collection.isFetching} />
    } else if (collection.isLoading) {
        body = <CollectionLoading />
    } else if (collection.error instanceof MemoryServiceError && collection.error.status === 404) {
        body = (
            <ListEmpty
                icon={Library}
                title="Collection not found"
                action={
                    <Button variant="outline" onClick={() => navigate({ to: '/deployments/memory' })}>
                        Back to Memory
                    </Button>
                }
            >
                It may have been deleted.
            </ListEmpty>
        )
    } else if (collection.isError || !c) {
        body = (
            <div className="px-4 py-3">
                <ErrorBand title="The collection did not load." onRetry={() => void collection.refetch()} retrying={collection.isFetching}>
                    {collection.error?.message}
                </ErrorBand>
            </div>
        )
    } else {
        body = (
            <div className="grid min-h-full lg:grid-cols-[minmax(0,1.15fr)_minmax(0,1fr)]">
                <AskPanel collection={c} linkedBy={linkedBy} onAdd={() => setAdding(true)} />
                <aside className="space-y-6 border-[var(--es-edge)] px-4 py-4 max-lg:border-t lg:border-l">
                    <DetailsSection collection={c} />
                    <LinkedSection
                        collection={c}
                        linkedBy={links ? linkedBy : undefined}
                        agentsError={agents.error?.message}
                        onRetryAgents={() => void agents.refetch()}
                        canEditAgents={canEditAgents}
                        onAttach={() => setAttaching(true)}
                    />
                    <SettingsSection collection={c} />
                </aside>
            </div>
        )
    }

    return (
        <div className="flex h-full w-full flex-col">
            {toolbar}
            {c && (
                <p className="border-b border-[var(--es-edge)] px-4 py-2.5 text-[13px] text-brand-main-200 md:hidden" {...replayMask}>
                    <strong className="font-medium text-brand-main-50">{c.name}</strong> holds {plural(c.documentCount, 'document')}.
                    {links && linkedBy.length > 0 && ` ${joinNames(linkedBy.map((a) => a.name))} ${linkedBy.length === 1 ? 'is' : 'are'} linked to it.`}
                </p>
            )}
            <div className="scrollbar-macos min-h-0 flex-1 overflow-y-auto">{body}</div>
            {c && (
                <>
                    <AddKnowledgeSheet
                        collectionName={c.name}
                        readers={(links?.readBy ?? []).map((a) => a.name)}
                        open={adding}
                        onOpenChange={setAdding}
                    />
                    {agents.data && <AttachDialog collection={c} agents={agents.data} open={attaching} onOpenChange={setAttaching} />}
                    <DeleteCollectionDialog
                        collection={c}
                        open={deleting}
                        onOpenChange={setDeleting}
                        onDeleted={() => navigate({ to: '/deployments/memory' })}
                    />
                </>
            )}
        </div>
    )
}

function CollectionLoading() {
    return (
        <div role="status" aria-label="Loading collection" className="grid lg:grid-cols-[minmax(0,1.15fr)_minmax(0,1fr)]">
            <div className="space-y-3 px-4 py-4">
                <SkelLine className="w-40" />
                <SkelBlock className="h-9 w-full" />
            </div>
            <div className="space-y-4 border-[var(--es-edge)] px-4 py-4 max-lg:border-t lg:border-l">
                <SkelLine className="w-32" />
                {['w-24', 'w-20', 'w-28'].map((w, i) => (
                    <div key={i} className="flex gap-8">
                        <SkelLine className="w-20 opacity-70" />
                        <SkelLine className={w} />
                    </div>
                ))}
            </div>
        </div>
    )
}

// ─── Ask a question ──────────────────────────────────────────────────

type Passage = MemorySearchResult & { collectionName?: string }
type Ask =
    | { status: 'idle' }
    | { status: 'running' }
    | { status: 'done'; asked: string; passages: Passage[]; skipped: string[] }
    | { status: 'failed'; asked: string; error: string }

function useOrgId() {
    const { data: session } = useSession()
    return session?.user?.organizations?.[0]?.id ?? ''
}

function AskPanel({ collection, linkedBy, onAdd }: { collection: MemoryCollection; linkedBy: AgentRef[]; onAdd: () => void }) {
    const query = useQueryCollection()
    const orgId = useOrgId()
    const all = useCollections()
    const agents = useAgents({ includeHidden: true })
    const [question, setQuestion] = useState('')
    const [topK, setTopK] = useState('3')
    // 'collection', or the id of a reading agent: ask across what it reads.
    const [scope, setScope] = useState('collection')
    const [ask, setAsk] = useState<Ask>({ status: 'idle' })
    const readers = linkedBy.filter((a) => a.reads)
    const scopeAgent = readers.find((a) => a.id === scope)

    const run = async () => {
        const asked = question.trim()
        if (!asked || ask.status === 'running') return
        setAsk({ status: 'running' })
        try {
            if (!scopeAgent) {
                const passages = await query.mutateAsync({ collectionName: collection.name, query: asked, topK: Number(topK), minScore: 0 })
                setAsk({ status: 'done', asked, passages, skipped: [] })
                return
            }
            // As the agent: every collection it reads, 3 passages each, no
            // minimum score, the way the runtime asks (retriever.go).
            const agent = agents.data?.find((a) => a.id === scopeAgent.id)
            const ids = readAgentMemory(agent?.config).collections
            const names = ids.map((id) => all.data?.find((c) => c.id === id)?.name).filter((n): n is string => !!n)
            const settled = await Promise.allSettled(
                names.map((name) => queryCollection({ tenantId: orgId, collectionName: name, query: asked, topK: 3, minScore: 0 })),
            )
            const passages: Passage[] = []
            const skipped: string[] = []
            settled.forEach((r, i) => {
                if (r.status === 'fulfilled') passages.push(...r.value.map((p) => ({ ...p, collectionName: names[i] })))
                else skipped.push(names[i])
            })
            if (passages.length === 0 && skipped.length > 0) {
                const first = settled.find((r) => r.status === 'rejected') as PromiseRejectedResult
                throw first.reason
            }
            passages.sort((a, b) => b.score - a.score)
            setAsk({ status: 'done', asked, passages, skipped })
        } catch (err) {
            setAsk({ status: 'failed', asked, error: err instanceof Error ? err.message : 'The search did not finish.' })
        }
    }

    return (
        <section className="min-w-0">
            <div className="border-b border-[var(--es-edge)] px-4 py-3">
                <div className="flex flex-wrap items-baseline gap-x-2">
                    <h2 className="text-[13px] font-medium text-brand-main-50">Ask a question</h2>
                    <span className="text-xs text-brand-main-400">
                        {scopeAgent ? 'Preview what this agent could be handed' : 'Preview results from this collection'}
                    </span>
                </div>
                <form
                    className="mt-2 flex flex-wrap items-center gap-2"
                    onSubmit={(e) => {
                        e.preventDefault()
                        void run()
                    }}
                >
                    <div className="relative min-w-0 flex-1 basis-48">
                        <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-brand-main-400" aria-hidden />
                        <Input
                            value={question}
                            onChange={(e) => setQuestion(e.target.value)}
                            placeholder="Ask what a user would ask"
                            aria-label="Question"
                            className="h-8 pl-8 text-[13px]"
                            {...replayMask}
                        />
                    </div>
                    {readers.length > 0 && (
                        <Select value={scope} onValueChange={setScope}>
                            <SelectTrigger aria-label="Who is asking" className="h-8 w-auto max-w-44 gap-1.5 text-xs">
                                <SelectValue>
                                    <span className="truncate" {...replayMask}>
                                        {scopeAgent ? `As ${scopeAgent.name}` : 'This collection'}
                                    </span>
                                </SelectValue>
                            </SelectTrigger>
                            <SelectContent>
                                <SelectItem value="collection" className="text-xs">
                                    This collection
                                </SelectItem>
                                {readers.map((a) => (
                                    <SelectItem key={a.id} value={a.id} className="text-xs">
                                        As {a.name}, across everything it reads
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                    )}
                    {!scopeAgent && (
                        <Select value={topK} onValueChange={setTopK}>
                            <SelectTrigger aria-label="How many passages" className="h-8 w-auto gap-1.5 text-xs">
                                <SelectValue>{topK === '3' ? 'Top 3' : 'Top 10'}</SelectValue>
                            </SelectTrigger>
                            <SelectContent>
                                <SelectItem value="3" className="text-xs">
                                    Top 3, as agents get it
                                </SelectItem>
                                <SelectItem value="10" className="text-xs">
                                    Top 10, everything close
                                </SelectItem>
                            </SelectContent>
                        </Select>
                    )}
                    <Button type="submit" variant="outline" className="h-8 px-3 text-xs" disabled={!question.trim() || ask.status === 'running'}>
                        {ask.status === 'running' ? 'Asking...' : 'Ask'}
                    </Button>
                </form>
            </div>

            <AskResult ask={ask} onRetry={() => void run()} scoped={!!scopeAgent} />

            {ask.status === 'done' && (
                <div className="flex flex-wrap items-center gap-2 px-4 py-3 text-xs text-brand-main-400">
                    Missing an answer?
                    <Button variant="outline" className={ACTION} onClick={onAdd}>
                        <Plus className="size-3.5" aria-hidden />
                        Add knowledge
                    </Button>
                </div>
            )}
            <p className="px-4 pt-1 pb-4 text-xs text-brand-main-400">
                A preview. The console embeds the question with this collection's model; an agent embeds it with its own, so the passages it
                gets can differ.
            </p>
        </section>
    )
}

function AskResult({ ask, onRetry, scoped }: { ask: Ask; onRetry: () => void; scoped: boolean }) {
    const [open, setOpen] = useState<number>()
    if (ask.status === 'idle') return null
    if (ask.status === 'running') {
        return (
            <div role="status" aria-label="Searching" className="divide-y divide-[var(--es-edge)]">
                {['w-full', 'w-11/12', 'w-10/12'].map((w, i) => (
                    <div key={i} className="space-y-2 px-4 py-3">
                        <SkelLine className={w} />
                        <SkelLine className="h-2 w-32 opacity-70" />
                    </div>
                ))}
            </div>
        )
    }
    if (ask.status === 'failed') {
        return (
            <div className="px-4 py-3">
                <ErrorBand
                    title="Search could not finish"
                    onRetry={onRetry}
                    action={
                        <Link
                            to="/vault/llm-providers"
                            className="inline-flex h-7 items-center gap-1 rounded-md px-2 text-xs text-brand-main-200 hover:bg-[var(--es-hover)] hover:text-brand-main-50"
                        >
                            Check provider
                            <ArrowUpRight className="size-3.5" aria-hidden />
                        </Link>
                    }
                >
                    {ask.error} Your question is still here.
                </ErrorBand>
            </div>
        )
    }
    const v = previewVerdict(ask.passages)
    if (v.count === 0) {
        return (
            <ListEmpty compact icon={Search} title="No matching passages">
                Try a different question or add more documents to this collection.
                {ask.skipped.length > 0 && <span className="block text-warning" {...replayMask}>{joinNames(ask.skipped)} could not be searched.</span>}
            </ListEmpty>
        )
    }
    return (
        <div>
            <p className="border-b border-[var(--es-edge)] px-4 py-2.5 text-xs text-brand-main-200">
                <strong className="font-medium text-brand-main-50">{plural(v.count, 'matching passage')}.</strong> The highest score is{' '}
                {formatScore(v.best)}.
                {v.weak > 0 && (
                    <>
                        {' '}
                        {v.weak === 1 ? '1 is weak' : `${v.weak} are weak`} (under {WEAK_SCORE.toFixed(2)}).
                        {' '}Agents get weak passages too: automatic retrieval has no minimum score.
                    </>
                )}
                {ask.skipped.length > 0 && (
                    <span className="text-warning" {...replayMask}>
                        {' '}
                        {joinNames(ask.skipped)} could not be searched.
                    </span>
                )}
            </p>
            <ol className="divide-y divide-[var(--es-edge)] border-b border-[var(--es-edge)]">
                {ask.passages.map((p, i) => (
                    <PassageRow key={`${p.documentId}:${p.chunkIndex}:${i}`} index={i} passage={p} open={open === i} scoped={scoped} onToggle={() => setOpen(open === i ? undefined : i)} />
                ))}
            </ol>
        </div>
    )
}

function PassageRow({
    index,
    passage,
    open,
    scoped,
    onToggle,
}: {
    index: number
    passage: Passage
    open: boolean
    scoped: boolean
    onToggle: () => void
}) {
    const { source, ...meta } = passage.metadata
    const weak = passage.score < WEAK_SCORE
    const extra = Object.entries(meta)
    return (
        <li className={cn('px-4 py-3', open && 'bg-[var(--es-hover)]')}>
            <button type="button" onClick={onToggle} aria-expanded={open} className="flex w-full items-start gap-3 text-left">
                <span className="w-4 shrink-0 pt-0.5 font-mono text-xs text-brand-main-400 tabular-nums">{index + 1}</span>
                <span className="min-w-0 flex-1" {...replayMask}>
                    <span className={cn('block text-[13px] leading-5 text-brand-main-100', open ? 'whitespace-pre-wrap' : 'line-clamp-2')}>
                        {open ? passage.chunkText : passage.chunkText.replace(/\s+/g, ' ')}
                    </span>
                    <span className="mt-1 flex flex-wrap items-center gap-x-2.5 gap-y-0.5 font-mono text-[11px] text-brand-main-400">
                        {scoped && passage.collectionName && <span className="text-brand-main-200">{passage.collectionName}</span>}
                        <span>{source || 'no source'}</span>
                        <span className="font-sans">passage {passage.chunkIndex + 1}</span>
                        <span>doc {passage.documentId.slice(0, 8)}</span>
                        {open && extra.map(([k, val]) => <span key={k}>{`${k}=${val}`}</span>)}
                    </span>
                </span>
                <span className="flex shrink-0 items-center gap-2 pt-1">
                    <span aria-hidden className="h-1 w-10 overflow-hidden rounded-full bg-[var(--es-press)]">
                        <span
                            className={cn('block h-full rounded-full', weak ? 'bg-warning' : 'bg-brand-main-200')}
                            style={{ width: `${Math.max(4, Math.min(100, passage.score * 100))}%` }}
                        />
                    </span>
                    <span className={cn('w-9 text-right font-mono text-xs tabular-nums', weak ? 'text-warning' : 'text-brand-main-50')}>
                        {formatScore(passage.score)}
                    </span>
                </span>
            </button>
            {open && (
                <p className="mt-2 pl-7 font-mono text-[11px] break-all text-brand-main-400" {...replayMask}>
                    Document {passage.documentId}
                </p>
            )}
        </li>
    )
}

// ─── The facts ───────────────────────────────────────────────────────

function Fact({ label, children, mono }: { label: string; children: ReactNode; mono?: boolean }) {
    return (
        <div className="flex gap-4 border-t border-[var(--es-edge)] py-2 first:border-t-0">
            <dt className="w-28 shrink-0 text-xs text-brand-main-400">{label}</dt>
            <dd className={cn('min-w-0 text-[13px] text-brand-main-100', mono && 'font-mono text-xs')}>{children}</dd>
        </div>
    )
}

function DetailsSection({ collection }: { collection: MemoryCollection }) {
    return (
        <section>
            <GroupLabel className="text-[13px] text-brand-main-50">Collection details</GroupLabel>
            <p className="mt-1 text-xs text-brand-main-400" {...replayMask}>
                {collection.description || 'No description'}
            </p>
            <dl className="mt-2">
                <Fact label="Documents">{collection.documentCount.toLocaleString()}</Fact>
                <Fact label="Last written">
                    {writtenAgo(collection.updatedAt)}
                    {collection.updatedAt && <span className="text-brand-main-400"> · {formatDate(collection.updatedAt)}</span>}
                </Fact>
            </dl>
        </section>
    )
}

function SettingsSection({ collection }: { collection: MemoryCollection }) {
    return (
        <section>
            <GroupLabel className="text-[13px] text-brand-main-50">Search settings</GroupLabel>
            <dl className="mt-2">
                <Fact label="Embedding" mono>
                    {collection.embeddingModel || 'Gateway default'}
                    {collection.embeddingDimension > 0 && ` · ${collection.embeddingDimension}`}
                </Fact>
                <Fact label="Similarity">{similarity(collection.distanceMetric)}</Fact>
                <Fact label="Created">{formatDate(collection.createdAt)}</Fact>
            </dl>
        </section>
    )
}

function similarity(metric: string) {
    if (metric === 'dot_product') return 'Dot product'
    if (!metric) return 'Cosine'
    return metric.charAt(0).toUpperCase() + metric.slice(1)
}

function LinkedSection({
    collection,
    linkedBy,
    agentsError,
    onRetryAgents,
    canEditAgents,
    onAttach,
}: {
    collection: MemoryCollection
    /** Undefined while the agents are unknown. */
    linkedBy?: AgentRef[]
    agentsError?: string
    onRetryAgents: () => void
    canEditAgents: boolean
    onAttach: () => void
}) {
    const removeLink = useRemoveLink()
    return (
        <section>
            <div className="flex items-center justify-between gap-2">
                <GroupLabel count={linkedBy?.length} className="text-[13px] text-brand-main-50">
                    Linked agents
                </GroupLabel>
                {canEditAgents && linkedBy && (
                    <button
                        type="button"
                        onClick={onAttach}
                        className="inline-flex h-7 items-center gap-1.5 rounded-md px-2 text-xs text-brand-main-200 hover:bg-[var(--es-hover)] hover:text-brand-main-50"
                    >
                        <Link2 className="size-3.5" aria-hidden />
                        Attach to an agent
                    </button>
                )}
            </div>
            {agentsError ? (
                <ErrorBand className="mt-2" title="Could not load the agents" onRetry={onRetryAgents}>
                    {agentsError}
                </ErrorBand>
            ) : !linkedBy ? (
                <div className="mt-2 space-y-2">
                    <SkelLine className="w-32" />
                    <SkelLine className="w-24" />
                </div>
            ) : linkedBy.length === 0 ? (
                <ListEmpty compact icon={Bot} title="No linked agents">
                  No agents visible to you read this collection.
                </ListEmpty>
            ) : (
                <ul className="mt-1">
                    {linkedBy.map((a) => (
                        <li key={a.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-[var(--es-edge)] py-2 first:border-t-0">
                            <Link
                                to="/deployments/agents/$agentId"
                                params={{ agentId: a.id }}
                                className="group flex min-w-[14rem] flex-1 items-center gap-2"
                            >
                                <Bot className="size-3.5 shrink-0 text-brand-main-400" aria-hidden />
                                <span className="min-w-0">
                                    <span className="block truncate text-[13px] text-brand-main-50 group-hover:underline" {...replayMask}>
                                        {a.name}
                                    </span>
                                    <span className={cn('block text-xs', a.reads ? 'text-brand-main-400' : 'text-warning')}>
                                        {a.reads ? 'Searches it before every reply' : 'Automatic retrieval is off, so it never searches it'}
                                    </span>
                                </span>
                            </Link>
                            <Link
                                to="/deployments/agents/$agentId/memory"
                                params={{ agentId: a.id }}
                                className="inline-flex h-7 items-center gap-0.5 rounded-md px-1.5 text-xs text-brand-main-300 hover:bg-[var(--es-hover)] hover:text-brand-main-50"
                            >
                                Its own memory
                                <ChevronRight className="size-3.5" aria-hidden />
                            </Link>
                            {canEditAgents && (
                                <button
                                    type="button"
                                    disabled={removeLink.pending}
                                    onClick={() => void removeLink.remove(a.id, collection.id)}
                                    className="inline-flex h-7 items-center gap-1.5 rounded-md px-1.5 text-xs text-brand-main-300 hover:bg-[var(--es-hover)] hover:text-brand-main-50 disabled:opacity-50"
                                >
                                    <Unlink className="size-3.5" aria-hidden />
                                    {removeLink.pendingAgent === a.id ? 'Removing...' : 'Remove link'}
                                </button>
                            )}
                        </li>
                    ))}
                </ul>
            )}
        </section>
    )
}
