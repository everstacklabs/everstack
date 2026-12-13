import { Bot, SearchX } from 'lucide-react'
import { ListError } from '@/components/layout/shell/list-error'
/**
 * The agent list: one row per agent with its state, name, model, tools and
 * age. The page's toolbar row owns search, filters and New agent; this draws
 * the rows, their menu, and the loading, empty and no-match states.
 */
import { useMemo, useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { useAgents, useDeleteAgent, useUpdateAgent } from '@/hooks/deployments/use-agents'
import { useTerminateSandbox } from '@/hooks/deployments/use-sandbox'
import { AgentMode, AgentLifecycleMode, AgentLifecycleStatus, type AgentDefinition } from '@/server/agents'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { formatRelativeTime, formatTimestamp } from '@everstack/utils/functions/datetime'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
import { StateWord } from '@/components/deployments/sandbox/status-line'
import type { SandboxTone } from '@/components/deployments/sandbox/sandbox-model'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'

const {
    Dialog,
    DialogContent,
    DialogTitle,
    DialogDescription,
    AlertDialog,
    AlertDialogAction,
    AlertDialogCancel,
    AlertDialogContent,
    AlertDialogDescription,
    AlertDialogFooter,
    AlertDialogHeader,
    AlertDialogTitle,
    Button,
    Switch,
} = ui

export type AgentRoleFilter = 'primary' | 'subagent'
export type AgentRuntimeFilter = 'ephemeral' | 'persistent'

interface AgentListProps {
    onEdit?: (agent: AgentDefinition) => void
    /** Clears search and filters, offered when nothing matches them. */
    onClearFilters?: () => void
    search?: string
    role?: AgentRoleFilter
    runtime?: AgentRuntimeFilter
    includeHidden?: boolean
}

type AgentState = { label: string; tone: SandboxTone; busy?: boolean }

const LIFECYCLE_STATE: Record<number, AgentState> = {
    [AgentLifecycleStatus.CREATED]: { label: 'Created', tone: 'idle' },
    [AgentLifecycleStatus.PROVISIONING]: { label: 'Starting', tone: 'warn', busy: true },
    [AgentLifecycleStatus.RUNNING]: { label: 'Running', tone: 'ok' },
    [AgentLifecycleStatus.IDLE]: { label: 'Idle', tone: 'idle' },
    [AgentLifecycleStatus.SLEEPING]: { label: 'Sleeping', tone: 'idle' },
    [AgentLifecycleStatus.WAKING]: { label: 'Waking', tone: 'warn', busy: true },
    [AgentLifecycleStatus.FAILED]: { label: 'Failed', tone: 'bad' },
    [AgentLifecycleStatus.TERMINATED]: { label: 'Terminated', tone: 'idle' },
}

/**
 * What an agent is doing, said as one word: a persistent agent's lifecycle,
 * or how an ephemeral one runs. Disabling an agent does not stop its sandbox,
 * so a persistent agent keeps its lifecycle word; the Enabled switch says the rest.
 */
export function agentState(agent: AgentDefinition): AgentState {
    if (agent.lifecycleMode === AgentLifecycleMode.PERSISTENT) {
        return LIFECYCLE_STATE[agent.lifecycleStatus] ?? { label: 'Persistent', tone: 'idle' }
    }
    if (!agent.enabled) return { label: 'Disabled', tone: 'idle' }
    return { label: 'On demand', tone: 'idle' }
}

function createdSeconds(agent: AgentDefinition): number {
    return agent.createdAt?.seconds ? Number(agent.createdAt.seconds) : 0
}

export function AgentList({
    onEdit,
    onClearFilters,
    search = '',
    role,
    runtime,
    includeHidden = false,
}: AgentListProps) {
    const [deleteTarget, setDeleteTarget] = useState<AgentDefinition | null>(null)
    const [terminateTarget, setTerminateTarget] = useState<AgentDefinition | null>(null)
    const deleteAgentMutation = useDeleteAgent()
    const updateAgentMutation = useUpdateAgent()
    const terminateSandboxMutation = useTerminateSandbox()
    const listAgentsQuery = useAgents({
        includeHidden,
        mode: role === 'primary' ? AgentMode.PRIMARY : role === 'subagent' ? AgentMode.SUBAGENT : undefined,
        lifecycleMode: runtime,
    })
    const navigate = useNavigate()
    const sourceAgents = listAgentsQuery.data ?? []
    const filtered = !!(search.trim() || role || runtime || includeHidden)

    const rows = useMemo(() => {
        const term = search.trim().toLowerCase()
        const matched = term
            ? sourceAgents.filter(
                  (a) =>
                      a.name.toLowerCase().includes(term) ||
                      (a.description ?? '').toLowerCase().includes(term) ||
                      a.model.toLowerCase().includes(term),
              )
            : [...sourceAgents]
        return matched.sort((a, b) => createdSeconds(b) - createdSeconds(a))
    }, [sourceAgents, search])

    if (listAgentsQuery.isLoading) {
        return <SkelRows count={5} label="Loading agents" lead="dot" lines={1} meta trail="icon" flush className="es-rule-b" />
    }

    if (listAgentsQuery.error) {
        return (
            <ListError title="Couldn't load agents" error={listAgentsQuery.error} onRetry={listAgentsQuery.refetch} />
        )
    }

    if (sourceAgents.length === 0 && !filtered) {
        return (
            <ListEmpty
                icon={Bot}
                title="No agents yet"
            >
                An agent is a model with tools, memory and instructions. Run it from chat, a schedule, a webhook or a Studio workflow.
            </ListEmpty>
        )
    }

    if (rows.length === 0) {
        return (
            <ListEmpty
                icon={SearchX}
                title="No agents match"
                action={onClearFilters && <Button variant="outline" onClick={onClearFilters}>Show all agents</Button>}
            >
                Nothing here has those words in its name, description or model, or fits the filters that are on.
            </ListEmpty>
        )
    }

    const handleDelete = async (id: string) => {
        try {
            await deleteAgentMutation.mutateAsync(id)
            setDeleteTarget(null)
            toast.success('Agent deleted')
            listAgentsQuery.refetch()
        } catch {
            toast.error('Could not delete the agent')
        }
    }

    const handleToggleEnabled = async (agent: AgentDefinition) => {
        try {
            await updateAgentMutation.mutateAsync({ id: agent.id, enabled: !agent.enabled })
            toast.success(agent.enabled ? 'Agent disabled' : 'Agent enabled')
            listAgentsQuery.refetch()
        } catch {
            toast.error('Could not update the agent')
        }
    }

    const columns: ColumnConfig<AgentDefinition>[] = [
        {
            id: 'state',
            header: 'State',
            width: 128,
            minWidth: 112,
            render: (agent) => {
                const state = agentState(agent)
                return (
                    <StateWord tone={state.tone} busy={state.busy} className="text-sm">
                        {state.label}
                    </StateWord>
                )
            },
        },
        {
            id: 'name',
            mobilePrimary: true,
            header: 'Name',
            sizing: 'fluid',
            minWidth: 200,
            render: (agent) => (
                <div className="flex min-w-0 items-center gap-2.5 group-data-[slot=table-record]/record:flex-wrap group-data-[slot=table-record]/record:gap-y-1">
                    <span
                        aria-hidden
                        className="size-2 shrink-0 rounded-full bg-brand-main-400"
                        style={agent.color ? { backgroundColor: agent.color } : undefined}
                    />
                    <span
                        // The name keeps its width; the description gives way first.
                        className={cn(
                            'max-w-[24rem] shrink-0 truncate text-sm font-medium max-xl:max-w-full max-xl:shrink group-data-[slot=table-record]/record:min-w-0 group-data-[slot=table-record]/record:flex-1 group-data-[slot=table-record]/record:whitespace-normal group-data-[slot=table-record]/record:wrap-anywhere',
                            agent.enabled ? 'text-brand-main-50' : 'text-brand-main-300',
                        )}
                        {...replayMask}
                    >
                        {agent.name}
                    </span>
                    {agent.mode === AgentMode.SUBAGENT && <span className="shrink-0 text-xs text-brand-main-400">Subagent</span>}
                    {agent.hidden && <span className="shrink-0 text-xs text-brand-main-400">Hidden</span>}
                    {agent.description && (
                        <span className="hidden min-w-0 truncate text-xs text-brand-main-400 xl:inline" {...replayMask}>
                            {agent.description}
                        </span>
                    )}
                </div>
            ),
        },
        {
            id: 'model',
            header: 'Model',
            width: 200,
            minWidth: 140,
            render: (agent) => <span className="truncate font-mono text-xs text-brand-main-400">{agent.model || 'Default'}</span>,
        },
        {
            id: 'tools',
            header: 'Tools',
            width: 88,
            minWidth: 72,
            render: (agent) => (
                <span className="tabular-nums text-brand-main-200">{(agent.tools?.length ?? 0).toLocaleString()}</span>
            ),
        },
        {
            id: 'createdAt',
            header: 'Created',
            width: 128,
            minWidth: 112,
            render: (agent) => (
                <span className="truncate text-xs text-brand-main-400" title={formatTimestamp(agent.createdAt)}>
                    {formatRelativeTime(agent.createdAt)}
                </span>
            ),
        },
        {
            id: 'enabled',
            header: 'Enabled',
            width: 88,
            minWidth: 80,
            render: (agent) => (
                <div data-row-actions>
                    <Switch
                        checked={agent.enabled}
                        aria-label="Enabled"
                        onCheckedChange={() => handleToggleEnabled(agent)}
                        disabled={updateAgentMutation.isPending}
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
            render: (agent) => {
                // Terminate only means something for a persistent agent that
                // owns a live sandbox.
                const canTerminate =
                    agent.lifecycleMode === AgentLifecycleMode.PERSISTENT &&
                    !!agent.sandboxId &&
                    agent.lifecycleStatus !== AgentLifecycleStatus.TERMINATED &&
                    agent.lifecycleStatus !== AgentLifecycleStatus.FAILED &&
                    agent.lifecycleStatus !== AgentLifecycleStatus.CREATED
                return (
                    // The menu renders in a portal, so its clicks still bubble
                    // here through React; stop them before the row opens.
                    <div data-row-actions className="flex justify-end" onClick={(e) => e.stopPropagation()}>
                        <RowMenu label="Agent actions">
                            {onEdit && <RowMenuItem icon="lucide:pencil" label="Edit" onSelect={() => onEdit(agent)} />}
                            {canTerminate && (
                                <RowMenuItem icon="lucide:circle-stop" label="Terminate" onSelect={() => setTerminateTarget(agent)} />
                            )}
                            <RowMenuItem icon="lucide:trash-2" label="Delete" danger onSelect={() => setDeleteTarget(agent)} />
                        </RowMenu>
                    </div>
                )
            },
        },
    ]

    return (
        <div className="flex h-full min-h-0 w-full flex-1 flex-col overflow-hidden">
            <ResponsiveTable
                tableId="deployments.agents"
                columns={columns}
                data={rows}
                rowKey={(agent) => agent.id}
                onRowClick={(agent) => navigate({ to: '/deployments/agents/$agentId', params: { agentId: agent.id } })}
                rowClassName="group cursor-pointer transition-colors hover:bg-[var(--es-hover)]"
                minTableWidth="100%"
                forceLeftAlign
            />

            <Dialog open={deleteTarget !== null} onOpenChange={(open) => !open && setDeleteTarget(null)}>
                <DialogContent className="w-[500px]">
                    <DialogTitle>Delete agent</DialogTitle>
                    <DialogDescription className="text-brand-main-200">
                        Delete <strong className="font-medium text-brand-main-50" {...replayMask}>{deleteTarget?.name}</strong>? This cannot be undone, and its sessions stay without an agent.
                    </DialogDescription>
                    <div className="mt-4 flex justify-end gap-3">
                        <Button variant="outline" onClick={() => setDeleteTarget(null)} disabled={deleteAgentMutation.isPending}>
                            Cancel
                        </Button>
                        <Button
                            variant="destructive"
                            onClick={() => deleteTarget && handleDelete(deleteTarget.id)}
                            disabled={deleteAgentMutation.isPending}
                        >
                            {deleteAgentMutation.isPending ? 'Deleting...' : 'Delete'}
                        </Button>
                    </div>
                </DialogContent>
            </Dialog>

            <AlertDialog
                open={terminateTarget !== null}
                onOpenChange={(open) => {
                    if (!open && !terminateSandboxMutation.isPending) setTerminateTarget(null)
                }}
            >
                <AlertDialogContent className="sm:max-w-md">
                    <AlertDialogHeader>
                        <AlertDialogTitle>Terminate agent</AlertDialogTitle>
                        <AlertDialogDescription>
                            Stops <span className="font-medium" {...replayMask}>{terminateTarget?.name}</span> and
                            releases its sandbox.
                        </AlertDialogDescription>
                    </AlertDialogHeader>
                    <AlertDialogFooter>
                        <AlertDialogCancel disabled={terminateSandboxMutation.isPending}>Cancel</AlertDialogCancel>
                        <AlertDialogAction
                            disabled={terminateSandboxMutation.isPending || !terminateTarget?.sandboxId}
                            onClick={(e) => {
                                e.preventDefault()
                                if (!terminateTarget?.sandboxId) return
                                terminateSandboxMutation.mutate(terminateTarget.sandboxId, {
                                    onSuccess: () => {
                                        toast.success('Agent terminated')
                                        setTerminateTarget(null)
                                        listAgentsQuery.refetch()
                                    },
                                    onError: (err) => toast.error(`Could not terminate: ${err.message}`),
                                })
                            }}
                            variant="destructive"
                        >
                            {terminateSandboxMutation.isPending ? 'Terminating...' : 'Terminate'}
                        </AlertDialogAction>
                    </AlertDialogFooter>
                </AlertDialogContent>
            </AlertDialog>
        </div>
    )
}
