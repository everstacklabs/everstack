import { PageSummary } from '@/components/layout/shell/page-summary'
import { RelativeTime } from '@everstack/admin-core'
import { TABLE_HEADER_BAND, TABLE_HEADER_CELL } from '@/ui/table-styles'
import { ListError } from '@/components/layout/shell/list-error'
/**
 * Memory, organised by collection health: what needs a look, what agents
 * read before every reply, and what nothing reads. Collections joined to
 * agents in the browser (see memory-health.ts).
 */
import { useMemo, useState, type ReactNode } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { RuleIcon, SkelBlock, SkelLine } from '@everstack/ui/rows'
import { ChevronRight, Link2, Plus, TriangleAlert, Unlink } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PrimaryAction, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
import { usePermissions } from '@/hooks/auth'
import { useAgents } from '@/hooks/deployments/use-agents'
import { useCollectionLink, useCollections } from '@/hooks/deployments/use-memory'
import { replayMask } from '@/lib/replay-privacy'
import { isMemoryTurnedOff, type MemoryCollection } from '@/server/memory'
import { AddKnowledgeSheet } from './add-knowledge-sheet'
import { AttachDialog } from './agent-links'
import { CreateCollectionSheet } from './create-collection-sheet'
import { DeleteCollectionDialog } from './delete-collection-dialog'
import { buildMemoryHealth, joinNames, plural, type Attention, type CollectionHealth, type MemoryHealth } from './memory-health'
import { MemoryOff } from './memory-off'
import { AgentChip, GroupLabel } from './memory-parts'

const { Button, toast } = ui

/** The columns every collection row lines up on. */
const COLS = 'md:grid-cols-[32px_minmax(0,1.3fr)_minmax(0,1.5fr)_8rem_8rem_12rem]'
const ROW_GRID = `md:grid ${COLS} md:items-center md:gap-3`
const COLLECTION_GRID = 'md:grid md:grid-cols-[minmax(0,1.3fr)_minmax(0,1.5fr)_8rem_8rem_12rem] md:items-center md:gap-3'
const ROW_PAD = 'min-h-12 px-4 py-1.5'
const ACTION = 'h-7 gap-1.5 px-2.5 text-xs'

export function MemoryIndex({ search, onSearch }: { search: string; onSearch: (q: string) => void }) {
    const navigate = useNavigate()
    const collections = useCollections()
    const agents = useAgents({ includeHidden: true })
    const canEditAgents = usePermissions().can('resource:edit')
    const link = useCollectionLink()

    const [creating, setCreating] = useState(false)
    const [adding, setAdding] = useState<CollectionHealth>()
    const [attaching, setAttaching] = useState<MemoryCollection>()
    const [deleting, setDeleting] = useState<MemoryCollection>()
    const [unlinking, setUnlinking] = useState<string>()

    const turnedOff = isMemoryTurnedOff(collections.error)
    const health = useMemo(
        () => (collections.data && agents.data ? buildMemoryHealth(collections.data, agents.data) : undefined),
        [collections.data, agents.data],
    )

    const open = (name: string) => navigate({ to: '/deployments/memory/$collectionName', params: { collectionName: name } })

    const removeMissing = async (a: Extract<Attention, { kind: 'missing' }>) => {
        setUnlinking(a.agent.id)
        try {
            for (const id of a.missingIds) await link.mutateAsync({ agentId: a.agent.id, collectionId: id, linked: false })
            toast.success('Link removed')
        } catch (err) {
            toast.error(err instanceof Error ? `Could not remove the link: ${err.message}` : 'Could not remove the link')
        } finally {
            setUnlinking(undefined)
        }
    }

    const hasCollections = (collections.data?.length ?? 0) > 0
    const toolbar = (
        <PageTabsTrailing>
            <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
                {turnedOff ? (
                    <span className="px-1 text-[13px] text-brand-main-200">Memory is turned off</span>
                ) : hasCollections || search ? (
                    <ToolbarSearch
                        compact
                        label="Search collections"
                        placeholder="Search collections"
                        value={search}
                        onChange={onSearch}
                    />
                ) : collections.isSuccess ? (
                    <span className="px-1 text-[13px] text-brand-main-200">No collections yet</span>
                ) : (
                    <ToolbarSearch
                        compact
                        label="Search collections"
                        placeholder="Search collections"
                        value={search}
                        onChange={onSearch}
                    />
                )}
                <PrimaryAction compact
                    label="Create collection"
                    className="h-7"
                    onClick={() => setCreating(true)}
                    disabled={turnedOff || collections.isError}
                />
            </div>
        </PageTabsTrailing>
    )

    let body: ReactNode
    if (turnedOff) {
        body = <MemoryOff onCheckAgain={() => void collections.refetch()} checking={collections.isFetching} />
    } else if (collections.isError) {
        body = (
            <ListError title="Couldn't load collections" error={collections.error} onRetry={collections.refetch} retrying={collections.isFetching} />
        )
    } else if (collections.isLoading || (agents.isLoading && hasCollections)) {
        body = <IndexLoading />
    } else if (!hasCollections) {
        body = <FirstUse agentNames={(agents.data ?? []).map((a) => a.name)} onCreate={() => setCreating(true)} />
    } else if (!health) {
        // Collections loaded, agents did not: which agent reads what is unknown,
        // so nothing is called "not attached".
        body = (
            <UnjoinedList
                collections={collections.data!}
                search={search}
                onOpen={open}
                error={agents.error}
                onRetry={() => void agents.refetch()}
                retrying={agents.isFetching}
            />
        )
    } else {
        body = (
            <HealthList
                health={health}
                search={search}
                canEditAgents={canEditAgents}
                unlinking={unlinking}
                onOpen={open}
                onAdd={setAdding}
                onAttach={setAttaching}
                onDelete={setDeleting}
                onRemoveMissing={(a) => void removeMissing(a)}
                onClearSearch={() => onSearch('')}
            />
        )
    }

    return (
        <div className="flex h-full w-full flex-col">
            {toolbar}
            <div className="scrollbar-macos min-h-0 flex-1 overflow-y-auto">{body}</div>
            {health && !turnedOff && hasCollections && (
                <footer className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-[var(--es-edge)] px-4 py-2.5 text-xs text-brand-main-400">
                    <span>{plural(collections.data?.length ?? 0, 'collection')}</span>
                    <span aria-hidden>·</span>
                    <span>{plural(health.totalDocuments, 'document')}</span>
                    <span aria-hidden className="max-md:hidden">·</span>
                    <span className="max-md:basis-full">
                        How often agents search memory is not recorded yet, so this page shows what is stored and who reads it.
                    </span>
                </footer>
            )}

            <CreateCollectionSheet open={creating} onOpenChange={setCreating} agents={agents.data} />
            {adding && (
                <AddKnowledgeSheet
                    collectionName={adding.collection.name}
                    readers={adding.readBy.map((a) => a.name)}
                    open={!!adding}
                    onOpenChange={(o) => !o && setAdding(undefined)}
                />
            )}
            {attaching && (
                <AttachDialog
                    collection={attaching}
                    agents={agents.data ?? []}
                    open={!!attaching}
                    onOpenChange={(o) => !o && setAttaching(undefined)}
                />
            )}
            {deleting && (
                <DeleteCollectionDialog collection={deleting} open={!!deleting} onOpenChange={(o) => !o && setDeleting(undefined)} />
            )}
        </div>
    )
}

// ─── States ──────────────────────────────────────────────────────────

function IndexLoading() {
    return (
        <div role="status" aria-label="Loading collections">
            <div className="px-4 pt-4 pb-6">
                <SkelLine className="h-3 w-[30rem] max-w-full" />
            </div>
            <div className="divide-y divide-[var(--es-edge)] border-b border-[var(--es-edge)]">
                {['w-24', 'w-28', 'w-20', 'w-32', 'w-24'].map((w, i) => (
                    <div key={i} className={cn(ROW_PAD, 'flex items-center gap-4 md:grid', COLS)}>
                        <SkelBlock className="size-4 rounded" />
                        <div className="min-w-0 flex-1 space-y-2">
                            <SkelLine className={w} />
                            <SkelLine className="h-2 w-44 max-w-full opacity-70" />
                        </div>
                        <SkelLine className="hidden w-28 md:block" />
                        <SkelLine className="hidden w-20 md:block" />
                        <SkelLine className="hidden w-16 md:block" />
                        <span />
                    </div>
                ))}
            </div>
        </div>
    )
}

function FirstUse({ agentNames, onCreate }: { agentNames: string[]; onCreate: () => void }) {
    const steps: { title: string; detail: ReactNode; action?: ReactNode }[] = [
        {
            title: 'Create a collection',
            detail: 'Name it after what it holds, for example product-docs. The embedding model comes from your gateway settings.',
            action: (
                <Button variant="outline" className={ACTION} onClick={onCreate}>
                    Create collection
                </Button>
            ),
        },
        { title: 'Add knowledge and ask it a question', detail: 'Paste text or drop in files, then check that the right passages come back.' },
        {
            title: 'Attach it to an agent',
            detail:
                agentNames.length === 0 ? (
                    'Create an agent first, then attach the collection to it.'
                ) : (
                    <span {...replayMask}>
                        {agentNames.length === 1 ? '1 agent can read it' : `${agentNames.length} agents can read it`}:{' '}
                        {agentNames.length > 3
                            ? `${agentNames.slice(0, 3).join(', ')} and ${agentNames.length - 3} more`
                            : joinNames(agentNames)}
                        .
                    </span>
                ),
        },
    ]
    return (
        <section className="px-4 py-6">
            <h2 className="text-[15px] font-medium text-brand-main-50">Nothing stored yet</h2>
            <p className="mt-1 max-w-xl text-[13px] text-brand-main-300">
                A collection holds documents your agents can search by meaning. Attach one to an agent and the closest passages are
                handed to it before every reply.
            </p>
            <ol className="mt-4 divide-y divide-[var(--es-edge)] border-y border-[var(--es-edge)]">
                {steps.map((s, i) => (
                    <li key={s.title} className="flex flex-wrap items-center gap-3 py-2.5">
                        <span className="grid size-5 shrink-0 place-items-center rounded-full text-[11px] text-brand-main-300 shadow-[inset_0_0_0_1px_var(--es-edge-strong)]">
                            {i + 1}
                        </span>
                        <div className="min-w-0 flex-1">
                            <p className={cn('text-[13px]', i === 0 ? 'font-medium text-brand-main-50' : 'text-brand-main-200')}>{s.title}</p>
                            <p className="text-xs text-brand-main-400">{s.detail}</p>
                        </div>
                        {s.action}
                    </li>
                ))}
            </ol>
        </section>
    )
}

function matches(c: MemoryCollection, q: string) {
    return !q || `${c.name} ${c.description}`.toLowerCase().includes(q)
}

function NoMatch({ onClear }: { onClear: () => void }) {
    return (
        <div className="px-4 py-10 text-center">
            <p className="text-[13px] text-brand-main-200">No collections match this search.</p>
            <Button variant="outline" className={cn(ACTION, 'mt-3')} onClick={onClear}>
                Clear search
            </Button>
        </div>
    )
}

/** Collections without the agent join: the agents did not load. */
function UnjoinedList({
    collections,
    search,
    onOpen,
    error,
    onRetry,
    retrying,
}: {
    collections: MemoryCollection[]
    search: string
    onOpen: (name: string) => void
    error?: unknown
    onRetry: () => void
    retrying: boolean
}) {
    const q = search.trim().toLowerCase()
    const rows = collections.filter((c) => matches(c, q))
    return (
        <div>
            <ListError title="Couldn't load agents for these collections" error={error} onRetry={onRetry} retrying={retrying} />
            <ColumnHeads />
            <div className="divide-y divide-[var(--es-edge)] border-b border-[var(--es-edge)]">
                {rows.map((c) => (
                    <CollectionRow key={c.id} collection={c} onOpen={onOpen} readBy={<span className="text-xs text-brand-main-400">Unknown</span>} />
                ))}
            </div>
        </div>
    )
}

// ─── The populated page ──────────────────────────────────────────────

function Summary({ health, count }: { health: MemoryHealth; count: number }) {
    const issues = health.attention.length
    return (
        <PageSummary>
            <strong className="font-medium text-brand-main-50">{plural(count, 'collection')}</strong>{' '}
            {count === 1 ? 'holds' : 'hold'} <strong className="font-medium text-brand-main-50">{plural(health.totalDocuments, 'document')}</strong>.{' '}
            {health.searchedCount === 0
                ? 'No agent searches them automatically.'
                : count === 1
                  ? 'Agents search it automatically.'
                  : <>Agents search <strong>{health.searchedCount}</strong> of them automatically.</>}{' '}
            {issues === 0 ? 'Nothing needs attention.' : <><strong>{plural(issues, 'issue')}</strong> {issues === 1 ? 'needs' : 'need'} attention.</>}
        </PageSummary>
    )
}

function HealthList({
    health,
    search,
    canEditAgents,
    unlinking,
    onOpen,
    onAdd,
    onAttach,
    onDelete,
    onRemoveMissing,
    onClearSearch,
}: {
    health: MemoryHealth
    search: string
    canEditAgents: boolean
    unlinking?: string
    onOpen: (name: string) => void
    onAdd: (item: CollectionHealth) => void
    onAttach: (c: MemoryCollection) => void
    onDelete: (c: MemoryCollection) => void
    onRemoveMissing: (a: Extract<Attention, { kind: 'missing' }>) => void
    onClearSearch: () => void
}) {
    const q = search.trim().toLowerCase()
    const attention = health.attention.filter((a) =>
        a.kind === 'missing' ? !q || a.agent.name.toLowerCase().includes(q) : matches(a.item.collection, q),
    )
    const read = health.readEveryReply.filter((i) => matches(i.collection, q))
    const unread = health.notAttached.filter((i) => matches(i.collection, q))
    const count = health.byId.size

    const menu = (c: MemoryCollection, item: CollectionHealth) => (
        <RowMenu label="Collection actions">
            <RowMenuItem icon="lucide:plus" label="Add knowledge" onSelect={() => onAdd(item)} />
            {canEditAgents && <RowMenuItem icon="lucide:link" label="Attach to an agent" onSelect={() => onAttach(c)} />}
            <RowMenuItem icon="lucide:trash-2" label="Delete collection" danger onSelect={() => onDelete(c)} />
        </RowMenu>
    )

    return (
        <div className="pb-6">
            <Summary health={health} count={count} />
            {attention.length + read.length + unread.length === 0 && <NoMatch onClear={onClearSearch} />}

            {attention.length > 0 && (
                <section aria-labelledby="memory-attention">
                    <GroupLabel count={attention.length} className="px-4 pt-2 pb-2">
                        <span id="memory-attention">Needs attention</span>
                    </GroupLabel>
                    <div className="divide-y divide-[var(--es-edge)] border-y border-[var(--es-edge)]">
                        {attention.map((a) => (
                            <AttentionRow
                                key={a.key}
                                item={a}
                                canEditAgents={canEditAgents}
                                busy={a.kind === 'missing' && unlinking === a.agent.id}
                                onOpen={onOpen}
                                onAdd={onAdd}
                                onRemoveMissing={onRemoveMissing}
                                menu={a.kind === 'missing' ? undefined : menu(a.item.collection, a.item)}
                            />
                        ))}
                    </div>
                </section>
            )}

            {read.length > 0 && (
                <section aria-labelledby="memory-read" className="pt-5">
                    <GroupLabel count={read.length} className="px-4 pb-2">
                        <span id="memory-read">Read before every reply</span>
                    </GroupLabel>
                    <ColumnHeads />
                    <div className="divide-y divide-[var(--es-edge)] border-b border-[var(--es-edge)]">
                        {read.map((item) => (
                            <CollectionRow
                                key={item.collection.id}
                                collection={item.collection}
                                onOpen={onOpen}
                                readBy={
                                    <span className="flex min-w-0 flex-wrap gap-1">
                                        {item.readBy.map((a) => (
                                            <AgentChip key={a.id} name={a.name} />
                                        ))}
                                    </span>
                                }
                                trailing={
                                    <>
                                        <span className="hidden items-center gap-0.5 pr-1 text-xs text-brand-main-200 md:group-hover:inline-flex">
                                            Ask it
                                            <ChevronRight className="size-3.5" aria-hidden />
                                        </span>
                                        {menu(item.collection, item)}
                                    </>
                                }
                            />
                        ))}
                    </div>
                </section>
            )}

            {unread.length > 0 && (
                <section aria-labelledby="memory-unattached" className="pt-5">
                    <GroupLabel count={unread.length} className="px-4 pb-2">
                        <span id="memory-unattached">Not attached</span>
                    </GroupLabel>
                    <ColumnHeads />
                    <div className="divide-y divide-[var(--es-edge)] border-y border-[var(--es-edge)]">
                        {unread.map((item) => (
                            <CollectionRow
                                key={item.collection.id}
                                collection={item.collection}
                                onOpen={onOpen}
                                readBy={<span className="text-xs text-brand-main-400">No agent reads it</span>}
                                trailing={
                                    <>
                                        {canEditAgents && (
                                            <Button variant="outline" className={cn(ACTION, 'max-md:hidden')} onClick={() => onAttach(item.collection)}>
                                                <Link2 className="size-3.5" aria-hidden />
                                                Attach to an agent
                                            </Button>
                                        )}
                                        {menu(item.collection, item)}
                                    </>
                                }
                            />
                        ))}
                    </div>
                </section>
            )}
        </div>
    )
}

function ColumnHeads() {
    return (
        <div className={cn('hidden md:grid [&>span]:px-0', TABLE_HEADER_BAND, COLLECTION_GRID, 'px-4 [&>span]:bg-transparent')}>
            <span className={TABLE_HEADER_CELL}>Collection</span>
            <span className={TABLE_HEADER_CELL}>Read by</span>
            <span className={TABLE_HEADER_CELL}>Holds</span>
            <span className={TABLE_HEADER_CELL}>Last written</span>
            <span className={TABLE_HEADER_CELL} />
        </div>
    )
}

function CollectionName({ collection }: { collection: MemoryCollection }) {
    return (
        <div className="min-w-0" {...replayMask}>
            <Link
                to="/deployments/memory/$collectionName"
                params={{ collectionName: collection.name }}
                onClick={(e) => e.stopPropagation()}
                className="block truncate text-sm leading-5 font-medium text-brand-main-50 hover:underline focus-visible:underline focus-visible:outline-none"
            >
                {collection.name}
            </Link>
            <p className="truncate text-xs text-brand-main-400">{collection.description || 'No description'}</p>
        </div>
    )
}

function CollectionRow({
    collection,
    readBy,
    trailing,
    onOpen,
}: {
    collection: MemoryCollection
    readBy: ReactNode
    trailing?: ReactNode
    onOpen: (name: string) => void
}) {
    return (
        <div
            className={cn('group flex cursor-pointer items-center gap-3 transition-colors hover:bg-[var(--es-hover)]', ROW_PAD, COLLECTION_GRID)}
            onClick={() => onOpen(collection.name)}
        >
            <div className="flex min-w-0 flex-1 items-center gap-3">
                <RuleIcon icon="lucide:library" />
                <div className="min-w-0">
                    <CollectionName collection={collection} />
                    <div className="mt-1 md:hidden">{readBy}</div>
                </div>
            </div>
            <div className="hidden min-w-0 md:block">{readBy}</div>
            <span className="shrink-0 text-xs text-brand-main-200 tabular-nums max-md:text-right">
                <span className="text-brand-main-50">{collection.documentCount.toLocaleString()}</span>{' '}
                {collection.documentCount === 1 ? 'document' : 'documents'}
            </span>
            <span className="hidden text-xs text-brand-main-300 md:block"><RelativeTime value={collection.updatedAt} /></span>
            <div className="flex items-center justify-end gap-1" onClick={(e) => e.stopPropagation()}>
                {trailing}
            </div>
        </div>
    )
}

function AttentionRow({
    item,
    canEditAgents,
    busy,
    onOpen,
    onAdd,
    onRemoveMissing,
    menu,
}: {
    item: Attention
    canEditAgents: boolean
    busy: boolean
    onOpen: (name: string) => void
    onAdd: (item: CollectionHealth) => void
    onRemoveMissing: (a: Extract<Attention, { kind: 'missing' }>) => void
    menu?: ReactNode
}) {
    const grid = ROW_GRID
    let mark = <TriangleAlert className="size-4 shrink-0 text-warning" aria-hidden />
    let name: ReactNode
    let sentence: ReactNode
    let action: ReactNode
    if (item.kind === 'missing') {
        mark = <TriangleAlert className="size-4 shrink-0 text-danger" aria-hidden />
        name = (
            <Link
                to="/deployments/agents/$agentId"
                params={{ agentId: item.agent.id }}
                className="flex min-w-0 items-center gap-1.5 text-sm leading-5 font-medium text-brand-main-50 hover:underline"
                {...replayMask}
            >
                <span className="truncate">{item.agent.name}</span>
            </Link>
        )
        sentence =
            item.missingIds.length === 1
                ? 'A linked collection is missing. Remove the link, or the agent keeps looking for it.'
                : `${item.missingIds.length} linked collections are missing. Remove the links, or the agent keeps looking for them.`
        action = canEditAgents ? (
            <Button variant="outline" className={ACTION} disabled={busy} onClick={() => onRemoveMissing(item)}>
                <Unlink className="size-3.5" aria-hidden />
                {busy ? 'Removing...' : item.missingIds.length === 1 ? 'Remove link' : 'Remove links'}
            </Button>
        ) : null
    } else {
        const c = item.item.collection
        name = (
            <div className="min-w-0 cursor-pointer" onClick={() => onOpen(c.name)}>
                <CollectionName collection={c} />
            </div>
        )
        if (item.kind === 'empty') {
            const readers = item.item.readBy.map((a) => a.name)
            sentence = (
                <span {...replayMask}>
                    {joinNames(readers)} {readers.length === 1 ? 'searches' : 'search'} this empty collection before each reply.
                </span>
            )
            action = (
                <Button variant="outline" className={ACTION} onClick={() => onAdd(item.item)}>
                    <Plus className="size-3.5" aria-hidden />
                    Add knowledge
                </Button>
            )
        } else {
            const linkers = item.item.linkedBy.map((a) => a.name)
            sentence = (
                <span {...replayMask}>
                    {joinNames(linkers)} {linkers.length === 1 ? 'links' : 'link'} this collection, but automatic retrieval is off, so it
                    is never searched.
                </span>
            )
            const first = item.item.linkedBy[0]
            action = (
                <Link
                    to="/deployments/agents/$agentId/settings"
                    params={{ agentId: first.id }}
                    className="inline-flex h-7 items-center gap-1 rounded-md px-2 text-xs text-brand-main-200 hover:bg-[var(--es-hover)] hover:text-brand-main-50"
                >
                    Open agent settings
                    <ChevronRight className="size-3.5" aria-hidden />
                </Link>
            )
        }
    }
    return (
        <div className={cn('flex flex-wrap items-start gap-3', ROW_PAD, grid)}>
            <span className="es-control grid size-8 shrink-0 place-items-center rounded-md">{mark}</span>
            <div className="min-w-0 flex-1">
                {name}
                <p className="mt-0.5 text-xs text-brand-main-400 md:hidden">{sentence}</p>
            </div>
            <p className="hidden truncate text-[13px] text-brand-main-400 md:col-span-3 md:block">{sentence}</p>
            <div className="flex items-center justify-end gap-1 max-md:basis-full max-md:justify-start max-md:pl-7">
                {action}
                {menu}
            </div>
        </div>
    )
}
