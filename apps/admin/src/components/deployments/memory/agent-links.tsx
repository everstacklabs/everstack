/**
 * Which agents read a collection, changed from the Memory pages. Every write
 * goes through useCollectionLink: the agent's own settings, read fresh and
 * written back whole, the same field the agent form's "Auto-RAG collections"
 * writes. Gated like editing an agent (`resource:edit`).
 */
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { useEffect, useState } from 'react'
import { ui } from '@everstack/ui'
import { Bot } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { useCollectionLink } from '@/hooks/deployments/use-memory'
import { replayMask } from '@/lib/replay-privacy'
import { attachNote, readAgentMemory, type AgentLike } from './memory-health'
import { ErrorBand } from './memory-parts'

const { Button, Checkbox, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, toast } = ui

export interface ChecklistItem {
    id: string
    name: string
    checked: boolean
    /** What ticking it changes beyond the link. */
    note?: string
    error?: string
}

/** A list of agents to tick: the attach checklist. */
export function AgentChecklist({
    items,
    onToggle,
    disabled,
}: {
    items: ChecklistItem[]
    onToggle: (id: string, checked: boolean) => void
    disabled?: boolean
}) {
    return (
        <ul className="divide-y divide-[var(--es-edge)]">
            {items.map((item) => (
                <li key={item.id}>
                    <label className={cn('flex cursor-pointer items-start gap-3 py-2.5', disabled && 'cursor-default opacity-70')}>
                        <Checkbox
                            checked={item.checked}
                            disabled={disabled}
                            onCheckedChange={(v) => onToggle(item.id, v === true)}
                            className="mt-0.5"
                        />
                        <Bot className="mt-0.5 size-3.5 shrink-0 text-brand-main-400" aria-hidden />
                        <span className="min-w-0 flex-1">
                            <span className="block truncate text-[13px] text-brand-main-100" {...replayMask}>
                                {item.name}
                            </span>
                            {item.note && <span className="block text-xs text-brand-main-400">{item.note}</span>}
                            {item.error && <span className="block text-xs text-danger">{item.error}</span>}
                        </span>
                    </label>
                </li>
            ))}
        </ul>
    )
}

/** Remove one link, with the toast the page shows for it. */
export function useRemoveLink() {
    const link = useCollectionLink()
    return {
        pending: link.isPending,
        pendingAgent: link.isPending ? link.variables?.agentId : undefined,
        remove: (agentId: string, collectionId: string) =>
            link.mutateAsync({ agentId, collectionId, linked: false }).then(
                () => {
                    toast.success('Link removed')
                    return true
                },
                (err: unknown) => {
                    toast.error(err instanceof Error ? `Could not remove the link: ${err.message}` : 'Could not remove the link')
                    return false
                },
            ),
    }
}

/**
 * "Attach to an agent": tick the agents that should search this collection
 * before every reply. Saving writes only the agents whose box changed, one
 * at a time; a failed one keeps its box and its error, and Save tries it
 * again.
 */
export function AttachDialog({
    collection,
    agents,
    open,
    onOpenChange,
}: {
    collection: { id: string; name: string }
    agents: AgentLike[]
    open: boolean
    onOpenChange: (open: boolean) => void
}) {
    const link = useCollectionLink()
    const [wanted, setWanted] = useState<Record<string, boolean>>({})
    const [errors, setErrors] = useState<Record<string, string>>({})
    const [saving, setSaving] = useState(false)

    const linkedNow = (a: AgentLike) => readAgentMemory(a.config).collections.includes(collection.id)
    useEffect(() => {
        if (!open) return
        setWanted({})
        setErrors({})
    }, [open])

    const isChecked = (a: AgentLike) => wanted[a.id] ?? linkedNow(a)
    const changes = agents.filter((a) => isChecked(a) !== linkedNow(a))

    const save = async () => {
        setSaving(true)
        const nextErrors: Record<string, string> = {}
        let done = 0
        for (const a of changes) {
            try {
                await link.mutateAsync({ agentId: a.id, collectionId: collection.id, linked: isChecked(a) })
                done++
            } catch (err) {
                nextErrors[a.id] = err instanceof Error ? err.message : 'Could not save this agent'
            }
        }
        setSaving(false)
        setErrors(nextErrors)
        if (Object.keys(nextErrors).length === 0) {
            if (done > 0) toast.success(done === 1 ? 'Agent updated' : `${done} agents updated`)
            onOpenChange(false)
        }
    }

    const failed = Object.keys(errors).length
    return (
        <Dialog open={open} onOpenChange={(next) => !saving && onOpenChange(next)}>
            <DialogContent className="max-w-md">
                <DialogHeader>
                    <DialogTitle>Attach to an agent</DialogTitle>
                    <DialogDescription>
                        Ticked agents search <span {...replayMask}>{collection.name}</span> before every reply and get its 3
                        closest passages, however weak the match.
                    </DialogDescription>
                </DialogHeader>
                {agents.length === 0 ? (
                    <ListEmpty compact icon={Bot} title="No agents">
                        Create an agent, then attach this collection to it.
                    </ListEmpty>
                ) : (
                    <div className="max-h-80 overflow-y-auto">
                        <AgentChecklist
                            disabled={saving}
                            onToggle={(id, checked) => setWanted((w) => ({ ...w, [id]: checked }))}
                            items={agents.map((a) => ({
                                id: a.id,
                                name: a.name || a.id,
                                checked: isChecked(a),
                                note: isChecked(a) && !linkedNow(a) ? attachNote(a.config) : undefined,
                                error: errors[a.id],
                            }))}
                        />
                    </div>
                )}
                {failed > 0 && (
                    <ErrorBand title={failed === 1 ? '1 agent was not updated' : `${failed} agents were not updated`}>
                        The others were saved. Save tries the failed ones again.
                    </ErrorBand>
                )}
                <DialogFooter>
                    <Button variant="transparent" onClick={() => onOpenChange(false)} disabled={saving}>
                        Cancel
                    </Button>
                    <Button onClick={() => void save()} disabled={saving || changes.length === 0}>
                        {saving ? 'Saving...' : 'Save'}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    )
}
