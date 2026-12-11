/**
 * The function list: one row per function with its name, how it runs, what
 * it calls, when it was made and whether agents can call it. The page's tab
 * row owns search and New function; this draws the rows and their menu.
 */
import { useFunctions, useDeleteFunction, useUpdateFunction } from '@/hooks/deployments/use-functions'
import { type Function, ExecutionMode } from '@/server/functions'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { formatTimestamp } from '@everstack/utils/functions/index'
import { useMemo, useState } from 'react'
import { FunctionModeBadge } from './function-mode-badge'
import { safeBigIntToNumber } from '@/utils/trace-formatters'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
import { replayMask } from '@/lib/replay-privacy'

const { Dialog, DialogContent, DialogTitle, DialogDescription, Button, Switch } = ui

interface FunctionsTableProps {
    functions: Function[]
    onEdit?: (fn: Function) => void
}

const RUNTIME_LABELS: Record<string, string> = {
    nodejs20: 'Node.js 20',
    deno: 'Deno',
    python3: 'Python 3',
}

function createdSeconds(fn: Function): number {
    const seconds = fn.createdAt?.seconds
    if (!seconds) return 0
    return typeof seconds === 'bigint' ? safeBigIntToNumber(seconds) : Number(seconds)
}

/** What the function calls: a method and URL, or the runtime it runs in. */
function Target({ fn }: { fn: Function }) {
    const endpoint =
        fn.mode === ExecutionMode.WEBHOOK && fn.webhook
            ? { method: fn.webhook.method, url: fn.webhook.url }
            : fn.mode === ExecutionMode.PROXY && fn.proxy
              ? { method: fn.proxy.method, url: `${fn.proxy.baseUrl}${fn.proxy.path}` }
              : null
    if (endpoint) {
        return (
            <span className="flex min-w-0 items-center gap-2">
                <span className="shrink-0 font-mono text-xs text-brand-main-300">{endpoint.method}</span>
                <span className="truncate text-brand-main-200" {...replayMask}>
                    {endpoint.url}
                </span>
            </span>
        )
    }
    if (fn.mode === ExecutionMode.ISOLATED && fn.isolated) {
        return (
            <span className="truncate text-brand-main-200">
                {RUNTIME_LABELS[fn.isolated.runtime] ?? fn.isolated.runtime}
            </span>
        )
    }
    return <span className="text-brand-main-400">-</span>
}

export function FunctionsTable({ functions, onEdit }: FunctionsTableProps) {
    const [deleteTarget, setDeleteTarget] = useState<Function | null>(null)
    const deleteFunctionMutation = useDeleteFunction()
    const updateFunctionMutation = useUpdateFunction()
    const listFunctionsQuery = useFunctions()

    // Newest first.
    const rows = useMemo(() => [...functions].sort((a, b) => createdSeconds(b) - createdSeconds(a)), [functions])

    const handleDelete = async (id: string) => {
        try {
            await deleteFunctionMutation.mutateAsync(id)
            setDeleteTarget(null)
            toast.success('Function deleted')
            listFunctionsQuery.refetch()
        } catch (error) {
            console.error('Failed to delete function:', error)
            toast.error('Could not delete the function')
        }
    }

    const handleToggleEnabled = async (fn: Function) => {
        try {
            await updateFunctionMutation.mutateAsync({
                id: fn.id,
                enabled: !fn.enabled,
            })
            toast.success(fn.enabled ? 'Function disabled' : 'Function enabled')
            listFunctionsQuery.refetch()
        } catch (error) {
            console.error('Failed to toggle function:', error)
            toast.error('Could not update the function')
        }
    }

    const columns: ColumnConfig<Function>[] = [
        {
            id: 'name',
            header: 'Name',
            sizing: 'fluid',
            minWidth: 200,
            render: (fn) => (
                <div className="flex min-w-0 items-center gap-2.5">
                    <span className="max-w-[24rem] shrink-0 truncate text-sm font-medium text-brand-main-50 max-xl:max-w-full max-xl:shrink" {...replayMask}>
                        {fn.name}
                    </span>
                    {fn.description && (
                        <span className="hidden min-w-0 truncate text-sm text-brand-main-400 xl:inline" {...replayMask}>
                            {fn.description}
                        </span>
                    )}
                </div>
            ),
        },
        {
            id: 'mode',
            header: 'Mode',
            width: 104,
            minWidth: 88,
            render: (fn) => <FunctionModeBadge mode={fn.mode} />,
        },
        {
            id: 'target',
            header: 'Target',
            width: 280,
            minWidth: 160,
            render: (fn) => <Target fn={fn} />,
        },
        {
            id: 'createdAt',
            header: 'Created',
            width: 168,
            minWidth: 140,
            render: (fn) => <span className="truncate text-brand-main-400">{formatTimestamp(fn.createdAt)}</span>,
        },
        {
            id: 'enabled',
            header: 'Enabled',
            width: 88,
            minWidth: 80,
            render: (fn) => (
                <div data-row-actions>
                    <Switch
                        aria-label="Enabled"
                        checked={fn.enabled}
                        onCheckedChange={() => handleToggleEnabled(fn)}
                        disabled={updateFunctionMutation.isPending}
                    />
                </div>
            ),
        },
        {
            id: 'actions',
            header: '',
            width: 56,
            minWidth: 56,
            maxWidth: 56,
            resizable: false,
            render: (fn) => (
                <div data-row-actions className="flex justify-end">
                    <RowMenu label="Function actions">
                        <RowMenuItem icon="lucide:square-pen" label="Edit" onSelect={() => onEdit?.(fn)} />
                        <RowMenuItem icon="lucide:trash-2" label="Delete" danger onSelect={() => setDeleteTarget(fn)} />
                    </RowMenu>
                </div>
            ),
        },
    ]

    return (
        <div className="flex h-full min-h-0 w-full flex-1 flex-col overflow-hidden">
            <ResponsiveTable
                tableId="deployments.functions"
                columns={columns}
                data={rows}
                rowKey={(fn) => fn.id}
                rowClassName="min-h-11"
                minTableWidth="100%"
                forceLeftAlign
            />

            <Dialog open={deleteTarget !== null} onOpenChange={(open) => !open && setDeleteTarget(null)}>
                <DialogContent className="w-[500px]">
                    <DialogTitle>Delete function</DialogTitle>
                    <DialogDescription className="text-brand-main-200">
                        Delete <strong className="font-medium text-brand-main-50" {...replayMask}>{deleteTarget?.name}</strong>? This cannot be undone, and anything that calls this function will stop working.
                    </DialogDescription>
                    <div className="mt-4 flex justify-end gap-3">
                        <Button
                            variant="outline"
                            onClick={() => setDeleteTarget(null)}
                            disabled={deleteFunctionMutation.isPending}
                        >
                            Cancel
                        </Button>
                        <Button
                            variant="destructive"
                            onClick={() => deleteTarget && handleDelete(deleteTarget.id)}
                            disabled={deleteFunctionMutation.isPending}
                        >
                            {deleteFunctionMutation.isPending ? 'Deleting...' : 'Delete'}
                        </Button>
                    </div>
                </DialogContent>
            </Dialog>
        </div>
    )
}
