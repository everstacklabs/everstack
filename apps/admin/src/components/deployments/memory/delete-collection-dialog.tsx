import { useEffect, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Bot, Link2, RefreshCw, Trash2 } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { usePermissions } from '@/hooks/auth'
import { useAgents } from '@/hooks/deployments/use-agents'
import { useDeleteCollection } from '@/hooks/deployments/use-memory'
import { replayMask } from '@/lib/replay-privacy'
import type { MemoryCollection } from '@/server/memory'
import { useRemoveLink } from './agent-links'
import { plural, readAgentMemory } from './memory-health'
import { ErrorBand } from './memory-parts'

const {
    AlertDialog,
    AlertDialogContent,
    AlertDialogDescription,
    AlertDialogFooter,
    AlertDialogHeader,
    AlertDialogTitle,
    Button,
    Input,
    toast,
} = ui

/**
 * Delete a collection. The gateway does not check which agents point at a
 * collection, so this dialog does, in the browser: it reloads every agent
 * this console can list (hidden ones included) and blocks the delete while
 * any of them still names the collection. It is a check of what this console
 * can see, not a guarantee, and the copy says so.
 */
export function DeleteCollectionDialog({
    collection,
    open,
    onOpenChange,
    onDeleted,
}: {
    collection: MemoryCollection
    open: boolean
    onOpenChange: (open: boolean) => void
    onDeleted?: () => void
}) {
    const agents = useAgents({ includeHidden: true })
    const canEditAgents = usePermissions().can('resource:edit')
    const removeLink = useRemoveLink()
    const del = useDeleteCollection()
    const [typed, setTyped] = useState('')
    const [deleteError, setDeleteError] = useState<string>()

    useEffect(() => {
        if (!open) return
        setTyped('')
        setDeleteError(undefined)
        // A fresh look every time: links may have changed since the page loaded.
        void agents.refetch()
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [open])

    const checking = agents.isFetching && !agents.isRefetchError
    const linked = (agents.data ?? []).filter((a) => readAgentMemory(a.config).collections.includes(collection.id))
    const blocked = linked.length > 0
    const unknown = agents.isError || !agents.data

    const remove = async () => {
        setDeleteError(undefined)
        try {
            await del.mutateAsync(collection.name)
            toast.success('Collection deleted')
            onOpenChange(false)
            onDeleted?.()
        } catch (err) {
            setDeleteError(err instanceof Error ? err.message : 'Could not delete the collection')
        }
    }

    const checkAgain = (
        <Button variant="outline" className="gap-1.5" onClick={() => void agents.refetch()} disabled={agents.isFetching}>
            <RefreshCw className={cn('size-3.5', agents.isFetching && 'animate-spin')} aria-hidden />
            Check again
        </Button>
    )

    let body
    let footer
    if (unknown && !checking) {
        body = (
            <ErrorBand title="Could not check which agents use it">
                {agents.error?.message ?? 'The agent list did not load.'} Deleting waits until the check works.
            </ErrorBand>
        )
        footer = checkAgain
    } else if (checking && !agents.data) {
        body = <p className="text-[13px] text-brand-main-300">Checking which agents use this collection...</p>
        footer = null
    } else if (blocked) {
        body = (
            <>
                <ul className="divide-y divide-[var(--es-edge)] rounded-lg bg-[var(--es-hover)]">
                    {linked.map((a) => (
                        <li key={a.id} className="flex items-center gap-2.5 px-3 py-2">
                            <Bot className="size-3.5 shrink-0 text-brand-main-400" aria-hidden />
                            <span className="min-w-0 flex-1 truncate text-[13px] font-medium text-brand-main-50" {...replayMask}>
                                {a.name || a.id}
                            </span>
                            <Link
                                to="/deployments/agents/$agentId"
                                params={{ agentId: a.id }}
                                className="text-xs text-brand-main-300 hover:text-brand-main-50"
                            >
                                Open agent
                            </Link>
                            {canEditAgents && (
                                <Button
                                    variant="outline"
                                    size="xs"
                                    className="h-7 gap-1.5 px-2"
                                    disabled={removeLink.pending}
                                    onClick={() => void removeLink.remove(a.id, collection.id)}
                                >
                                    <Link2 className="size-3.5" aria-hidden />
                                    {removeLink.pendingAgent === a.id ? 'Removing...' : 'Remove link'}
                                </Button>
                            )}
                        </li>
                    ))}
                </ul>
                <p className="text-xs text-brand-main-400">
                    Removing a link stops that agent searching it.{' '}
                    {collection.documentCount === 1 ? 'The 1 document stays' : `All ${plural(collection.documentCount, 'document')} stay`} in the
                    collection until you delete it.
                </p>
            </>
        )
        footer = checkAgain
    } else {
        body = (
            <>
                <div className="flex items-start gap-2.5 rounded-lg bg-[var(--es-hover)] px-3 py-2.5 text-[13px] text-brand-main-200">
                    <Bot className="mt-0.5 size-3.5 shrink-0 text-brand-main-400" aria-hidden />
                    <span>
                        No agent this console can see links this collection. Agents and apps outside this console are not
                        checked.
                    </span>
                </div>
                <div className="space-y-1.5">
                    <label htmlFor="confirm-collection-name" className="block text-xs text-brand-main-200">
                        Type <span className="font-mono text-brand-main-50" {...replayMask}>{collection.name}</span> to confirm
                    </label>
                    <Input
                        id="confirm-collection-name"
                        value={typed}
                        onChange={(e) => setTyped(e.target.value)}
                        autoComplete="off"
                        className="font-mono text-xs"
                        {...replayMask}
                    />
                </div>
                {deleteError && <ErrorBand title="The collection was not deleted">{deleteError}</ErrorBand>}
            </>
        )
        footer = (
            <Button variant="destructive" className="gap-1.5" disabled={typed !== collection.name || del.isPending || agents.isFetching}onClick={() => void remove()}>
                <Trash2 className="size-3.5" aria-hidden />
                {del.isPending ? 'Deleting...' : 'Delete collection'}
            </Button>
        )
    }

    const showBlocked = blocked && !(unknown && !checking)
    return (
        <AlertDialog open={open} onOpenChange={(next) => !del.isPending && onOpenChange(next)}>
            <AlertDialogContent className="max-w-md">
                <AlertDialogHeader>
                    <AlertDialogTitle className="flex items-center gap-2">
                        {showBlocked ? <Link2 className="size-4 text-brand-main-300" aria-hidden /> : <Trash2 className="size-4 text-brand-main-300" aria-hidden />}
                        {showBlocked ? 'Review agent links' : <span {...replayMask}>Delete {collection.name}?</span>}
                    </AlertDialogTitle>
                    <AlertDialogDescription asChild>
                        {showBlocked ? (
                            <p>
                                {linked.length === 1 ? '1 agent' : `${linked.length} agents`} this console can see{' '}
                                {linked.length === 1 ? 'uses' : 'use'}{' '}
                                <span className="font-medium text-brand-main-50" {...replayMask}>{collection.name}</span>. Remove{' '}
                                {linked.length === 1 ? 'the link' : 'the links'} before deleting it.
                            </p>
                        ) : (
                            <p>
                                This permanently removes the collection and all{' '}
                                <span className="font-medium text-brand-main-50">{plural(collection.documentCount, 'document')}</span>. Any app
                                or workflow that searches it by name will need a different collection.
                            </p>
                        )}
                    </AlertDialogDescription>
                </AlertDialogHeader>
                <div className="space-y-3">{body}</div>
                <AlertDialogFooter>
                    <Button variant="transparent" onClick={() => onOpenChange(false)} disabled={del.isPending}>
                        Cancel
                    </Button>
                    {footer}
                </AlertDialogFooter>
            </AlertDialogContent>
        </AlertDialog>
    )
}
