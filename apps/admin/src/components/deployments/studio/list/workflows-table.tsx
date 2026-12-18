/**
 * The workflow list: one row per workflow with whether it is published, its
 * name, size, version and when it last changed. The page's tab row owns
 * search and New workflow; this draws the rows and their menu.
 */
import { useNavigate } from '@tanstack/react-router'
import { useDeleteWorkflow } from '@/hooks/deployments/use-workflows'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { formatRelativeTime, formatTimestamp } from '@everstack/utils/functions/datetime'
import { useMemo, useState } from 'react'
import type { Workflow } from '@/server/workflows'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
import { StateWord } from '@/components/deployments/sandbox/status-line'
import { replayMask } from '@/lib/replay-privacy'

const { Dialog, DialogContent, DialogTitle, DialogDescription, Button } = ui

function changedSeconds(w: Workflow): number {
    const at = w.updatedAt ?? w.createdAt
    return at?.seconds ? Number(at.seconds) : 0
}

export function WorkflowsTable({ workflows }: { workflows: Workflow[] }) {
    const navigate = useNavigate()
    const [deleteTarget, setDeleteTarget] = useState<Workflow | null>(null)
    const deleteWorkflowMutation = useDeleteWorkflow()

    // Most recently changed first: the workflow being worked on is on top.
    const rows = useMemo(() => [...workflows].sort((a, b) => changedSeconds(b) - changedSeconds(a)), [workflows])

    const open = (w: Workflow) => navigate({ to: '/deployments/studio/$workflowId', params: { workflowId: w.id } })

    const handleDelete = async (id: string) => {
        try {
            await deleteWorkflowMutation.mutateAsync(id)
            setDeleteTarget(null)
            toast.success('Workflow deleted')
        } catch (error) {
            console.error('Failed to delete workflow:', error)
            toast.error('Could not delete the workflow')
        }
    }

    const columns: ColumnConfig<Workflow>[] = [
        {
            id: 'state',
            header: 'State',
            width: 128,
            minWidth: 112,
            render: (w) => (
                <StateWord tone={w.enabled ? 'ok' : 'idle'} className="text-sm">
                    {w.enabled ? 'Published' : 'Draft'}
                </StateWord>
            ),
        },
        {
            id: 'name',
            header: 'Name',
            sizing: 'fluid',
            minWidth: 200,
            render: (w) => (
                <div className="flex min-w-0 items-center gap-2.5">
                    <span className="max-w-[24rem] shrink-0 truncate text-sm font-medium text-brand-main-50 max-xl:max-w-full max-xl:shrink" {...replayMask}>
                        {w.name || 'Untitled workflow'}
                    </span>
                    {w.description && (
                        <span className="hidden min-w-0 truncate text-sm text-brand-main-400 xl:inline" {...replayMask}>
                            {w.description}
                        </span>
                    )}
                </div>
            ),
        },
        {
            id: 'steps',
            header: 'Steps',
            width: 88,
            minWidth: 72,
            render: (w) => <span className="tabular-nums text-brand-main-200">{(w.nodes?.length ?? 0).toLocaleString()}</span>,
        },
        {
            id: 'version',
            header: 'Version',
            width: 96,
            minWidth: 80,
            render: (w) => <span className="tabular-nums text-brand-main-200">v{w.version || 1}</span>,
        },
        {
            id: 'updatedAt',
            header: 'Changed',
            width: 128,
            minWidth: 112,
            render: (w) => {
                const at = w.updatedAt ?? w.createdAt
                return at ? (
                    <span className="truncate text-brand-main-400" title={formatTimestamp(at)}>
                        {formatRelativeTime(at)}
                    </span>
                ) : null
            },
        },
        {
            id: 'actions',
            header: '',
            width: 56,
            minWidth: 56,
            maxWidth: 56,
            resizable: false,
            render: (w) => (
                // The menu renders in a portal; its clicks still bubble here
                // through React, so stop them before the row opens.
                <div data-row-actions className="flex justify-end" onClick={(e) => e.stopPropagation()}>
                    <RowMenu label="Workflow actions">
                        <RowMenuItem icon="lucide:square-pen" label="Open in Studio" onSelect={() => open(w)} />
                        <RowMenuItem icon="lucide:trash-2" label="Delete" danger onSelect={() => setDeleteTarget(w)} />
                    </RowMenu>
                </div>
            ),
        },
    ]

    return (
        <div className="flex h-full min-h-0 w-full flex-1 flex-col overflow-hidden">
            <ResponsiveTable
                tableId="deployments.studio"
                columns={columns}
                data={rows}
                rowKey={(w) => w.id}
                onRowClick={open}
                rowClassName="group min-h-11 cursor-pointer transition-colors hover:bg-[var(--es-hover)]"
                minTableWidth="100%"
                forceLeftAlign
            />

            <Dialog open={deleteTarget !== null} onOpenChange={(o) => !o && setDeleteTarget(null)}>
                <DialogContent className="w-[500px]">
                    <DialogTitle>Delete workflow</DialogTitle>
                    <DialogDescription className="text-brand-main-200">
                        Delete <strong className="font-medium text-brand-main-50" {...replayMask}>{deleteTarget?.name || 'Untitled workflow'}</strong>? This cannot be undone.
                    </DialogDescription>
                    <div className="mt-4 flex justify-end gap-3">
                        <Button variant="outline" onClick={() => setDeleteTarget(null)} disabled={deleteWorkflowMutation.isPending}>
                            Cancel
                        </Button>
                        <Button
                            variant="destructive"
                            onClick={() => deleteTarget && handleDelete(deleteTarget.id)}
                            disabled={deleteWorkflowMutation.isPending}
                        >
                            {deleteWorkflowMutation.isPending ? 'Deleting...' : 'Delete'}
                        </Button>
                    </div>
                </DialogContent>
            </Dialog>
        </div>
    )
}
