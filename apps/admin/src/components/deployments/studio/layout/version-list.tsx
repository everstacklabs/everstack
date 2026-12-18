import { useState } from 'react'
import { Box, Check, ChevronRight, Circle, Clock, Eye, FileText, GitBranch, TriangleAlert, Type, Zap, type LucideIcon } from 'lucide-react'
import { SkelRows } from '@everstack/ui/rows'
import { ui } from '@everstack/ui'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { useWorkflowVersionHistory } from '@/hooks/deployments/use-workflows'
import { replayBlock } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import { useStudioStore } from '@/stores/studio-store'
import type { WorkflowChangeDetail, WorkflowVersionEntry } from '@/server/workflows'

const { Collapsible, CollapsibleTrigger, CollapsibleContent } = ui
const categories = new Map<string, [string, LucideIcon]>([
    ['nodes', ['Nodes', Box]], ['edges', ['Connections', GitBranch]], ['name', ['Name', Type]],
    ['description', ['Description', FileText]], ['status', ['Status', Zap]],
])

function relativeTime(timestamp: WorkflowVersionEntry['timestamp']) {
    if (!timestamp) return ''
    const date = new Date(Number(timestamp.seconds) * 1000)
    const minutes = Math.floor((Date.now() - date.getTime()) / 60_000)
    if (minutes < 1) return 'Just now'
    if (minutes < 60) return `${minutes}m ago`
    if (minutes < 1440) return `${Math.floor(minutes / 60)}h ago`
    if (minutes < 10080) return `${Math.floor(minutes / 1440)}d ago`
    return date.toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' })
}

export function VersionChange({ detail }: { detail: WorkflowChangeDetail }) {
    const [label, Icon] = categories.get(detail.category) ?? [detail.category, Circle]
    return <span className="flex min-w-0 items-center gap-1.5 text-xs">
        <Icon aria-hidden className="size-3.5 shrink-0 text-brand-main-400" />
        <span className="truncate" {...replayBlock}>{detail.category === 'status' ? detail.summary : [label, detail.summary].join(' · ')}</span>
    </span>
}

function VersionEntry({ entry, selected, onSelect }: {
    entry: WorkflowVersionEntry
    selected: boolean
    onSelect: (version: number) => void
}) {
    const [open, setOpen] = useState(false)
    const summary = entry.details.length ? entry.details.map((detail) => detail.category === 'status'
        ? detail.summary : (categories.get(detail.category)?.[0] || detail.category) + ' updated').join(', ')
        : entry.changes.join(', ') || 'Published'
    return <Collapsible open={open} onOpenChange={setOpen} aria-current={selected || undefined}>
        <CollapsibleTrigger className="group flex w-full items-start gap-3 rounded-md py-2 text-left hover:bg-[var(--es-hover)]">
            <span className={cn('relative z-10 mt-0.5 grid size-4 shrink-0 place-items-center rounded-full border border-[var(--es-edge-strong)] bg-[var(--es-raised-bg)]',
                selected && 'border-[var(--es-selected-border)] bg-[var(--es-press)]')}>
                {selected && <Check aria-hidden className="size-2.5" strokeWidth={2.5} />}
            </span>
            <span className="min-w-0 flex-1">
                <span className="flex items-center gap-2">
                    <span className={cn('rounded border border-[var(--es-edge)] px-1.5 font-mono text-[11px] leading-4',
                        selected && 'bg-[var(--es-press)] text-brand-main-50')}>v{entry.version}</span>
                    <span className="text-[11px] text-brand-main-400">{relativeTime(entry.timestamp)}</span>
                </span>
                <span className="mt-1 block truncate text-xs text-brand-main-300" {...replayBlock}>{summary}</span>
            </span>
            <ChevronRight aria-hidden className={cn('mr-1 mt-0.5 size-3.5 shrink-0 text-brand-main-400', open && 'rotate-90')} />
        </CollapsibleTrigger>
        <CollapsibleContent>
            <div className="ml-7 space-y-2 pb-3 text-xs text-brand-main-200" {...replayBlock}>
                {entry.details.length > 0 ? entry.details.map((detail, index) => <div key={index}>
                    <VersionChange detail={detail} />
                    {detail.items.length > 0 && <ul className="ml-5 mt-1 list-disc space-y-0.5 break-words text-brand-main-400">
                        {detail.items.map((item, i) => <li key={i}>{item}</li>)}
                    </ul>}
                </div>) : entry.changes.map((change, i) => <p key={i}>{change}</p>)}
                {!selected && <button type="button" onClick={() => onSelect(entry.version)} className={cn(QUIET_BUTTON, 'text-xs')}>
                    <Eye aria-hidden />View version
                </button>}
            </div>
        </CollapsibleContent>
    </Collapsible>
}

export function VersionList({ current, onSelect }: { current?: number; onSelect: (version: number) => void }) {
    const workflowId = useStudioStore((s) => s.workflowId)
    const { data: versions, isLoading, error } = useWorkflowVersionHistory(workflowId)
    return <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
        {isLoading ? <SkelRows count={4} label="Loading version history" lead="dot" lines={2} bare />
            : error ? <ListEmpty icon={TriangleAlert} title="Could not load version history">{error.message}</ListEmpty>
            : !versions?.length ? <ListEmpty icon={Clock} title="No version history yet">Publish a workflow to save its first version.</ListEmpty>
            : <div className="relative">
                <div className="absolute bottom-6 left-[7px] top-4 w-px bg-[var(--es-edge)]" />
                {[...versions].reverse().map((entry) => <VersionEntry key={entry.version} entry={entry}
                    selected={entry.version === current} onSelect={onSelect} />)}
            </div>}
    </div>
}
