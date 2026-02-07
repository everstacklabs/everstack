import { useMemo, useState } from 'react'
import { useAgents, useDeleteAgent, useUpdateAgent } from '@/hooks/deployments/use-agents'
import type { AgentDefinition } from '@/server/agents'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { Trash2, Pencil, ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { formatTimestamp } from '@everstack/utils/functions/index'
import { useSearch, useNavigate } from '@tanstack/react-router'

const { Dialog, DialogContent, DialogTitle, DialogDescription, Button, Switch } = ui

interface AgentListProps {
    agents: AgentDefinition[]
    onEdit?: (agent: AgentDefinition) => void
}

export function AgentList({ agents, onEdit }: AgentListProps) {
    const [deleteConfirmId, setDeleteConfirmId] = useState<string | null>(null)
    const [deleteConfirmName, setDeleteConfirmName] = useState<string>('')
    const deleteAgentMutation = useDeleteAgent()
    const updateAgentMutation = useUpdateAgent()
    const listAgentsQuery = useAgents()
    const navigate = useNavigate()

    const search = useSearch({ strict: false })

    const filteredAgents = useMemo(() => {
        let filtered = [...agents]

        const searchTerm = (search as Record<string, unknown>)?.search as string | undefined
        if (searchTerm) {
            const term = searchTerm.toLowerCase()
            filtered = filtered.filter(a =>
                a.name.toLowerCase().includes(term) ||
                a.description.toLowerCase().includes(term) ||
                a.model.toLowerCase().includes(term)
            )
        }

        filtered.sort((a, b) => {
            const aTime = a.createdAt?.seconds ? (typeof a.createdAt.seconds === 'bigint' ? Number(a.createdAt.seconds) : Number(a.createdAt.seconds)) : 0
            const bTime = b.createdAt?.seconds ? (typeof b.createdAt.seconds === 'bigint' ? Number(b.createdAt.seconds) : Number(b.createdAt.seconds)) : 0
            return bTime - aTime
        })

        return filtered
    }, [agents, search])

    const handleDelete = async (id: string) => {
        try {
            await deleteAgentMutation.mutateAsync(id)
            setDeleteConfirmId(null)
            setDeleteConfirmName('')
            toast.success('Agent deleted successfully')
            listAgentsQuery.refetch()
        } catch {
            toast.error('Failed to delete agent')
        }
    }

    const handleToggleEnabled = async (agent: AgentDefinition) => {
        try {
            await updateAgentMutation.mutateAsync({
                id: agent.id,
                enabled: !agent.enabled,
            })
            toast.success(`Agent ${agent.enabled ? 'disabled' : 'enabled'} successfully`)
            listAgentsQuery.refetch()
        } catch {
            toast.error('Failed to update agent')
        }
    }

    const columns: ColumnConfig<AgentDefinition>[] = [
        {
            id: 'name',
            header: 'Name',
            width: 180,
            minWidth: 140,
            render: (agent: AgentDefinition) => (
                <span className="truncate font-medium text-brand-secondary-100 text-xs">
                    {agent.name}
                </span>
            ),
        },
        {
            id: 'description',
            header: 'Description',
            width: 240,
            minWidth: 120,
            render: (agent: AgentDefinition) => (
                <span className="truncate text-xs text-brand-main-100">{agent.description || '-'}</span>
            ),
        },
        {
            id: 'model',
            header: 'Model',
            width: 160,
            minWidth: 120,
            render: (agent: AgentDefinition) => (
                <span className="text-xs text-brand-main-100 font-mono">{agent.model}</span>
            ),
        },
        {
            id: 'tools',
            header: 'Tools',
            width: 80,
            minWidth: 60,
            render: (agent: AgentDefinition) => (
                <span className="px-1.5 py-0.5 rounded text-[10px] font-medium bg-purple-500/20 text-purple-300">
                    {agent.tools.length}
                </span>
            ),
        },
        {
            id: 'createdAt',
            header: 'Created',
            width: 160,
            minWidth: 140,
            render: (agent: AgentDefinition) => (
                <span className="truncate text-xs text-brand-main-100">{formatTimestamp(agent.createdAt)}</span>
            ),
        },
        {
            id: 'enabled',
            header: 'Enabled',
            width: 80,
            minWidth: 80,
            render: (agent: AgentDefinition) => (
                <div data-row-actions>
                    <Switch
                        checked={agent.enabled}
                        onCheckedChange={() => handleToggleEnabled(agent)}
                        disabled={updateAgentMutation.isPending}
                    />
                </div>
            ),
        },
        {
            id: 'actions',
            header: '',
            width: 80,
            minWidth: 80,
            maxWidth: 80,
            resizable: false,
            render: (agent: AgentDefinition) => (
                <div className="flex items-center gap-2 justify-center" data-row-actions>
                    <button
                        type="button"
                        className="p-1 rounded hover:bg-blue-500/20 hover:text-blue-400 transition-colors"
                        onClick={() => onEdit?.(agent)}
                        title="Edit agent"
                    >
                        <Pencil size={14} />
                    </button>
                    <button
                        type="button"
                        className="p-1 rounded hover:bg-red-500/20 hover:text-red-400 transition-colors"
                        onClick={() => {
                            setDeleteConfirmId(agent.id)
                            setDeleteConfirmName(agent.name)
                        }}
                        title="Delete agent"
                    >
                        <Trash2 size={14} />
                    </button>
                </div>
            ),
        },
    ]

    return (
        <div className="flex-1 min-h-0 w-full h-full overflow-hidden flex flex-col">
            <ResponsiveTable
                columns={columns}
                data={filteredAgents}
                enableResizing={true}
                minTableWidth="100%"
                emptyMessage={agents.length === 0 ? 'No agents found.' : 'No agents match your search.'}
                onRowClick={(agent) => navigate({ to: '/deployments/agents/$agentId', params: { agentId: agent.id } })}
                rowKey={(agent) => agent.id}
            />

            <Dialog open={deleteConfirmId !== null} onOpenChange={(open) => !open && setDeleteConfirmId(null)}>
                <DialogContent className="w-[500px]">
                    <DialogTitle>Delete Agent</DialogTitle>
                    <DialogDescription className="text-brand-main-100">
                        Are you sure you want to delete <strong className="text-brand-main-100">{deleteConfirmName}</strong>? This action cannot be undone and all sessions for this agent will be orphaned.
                    </DialogDescription>
                    <div className="flex justify-end gap-3 mt-4">
                        <Button variant="outline" onClick={() => setDeleteConfirmId(null)} disabled={deleteAgentMutation.isPending}>
                            Cancel
                        </Button>
                        <Button
                            variant="destructive"
                            className="bg-destructive/60 text-brand-main-100 hover:bg-destructive/90"
                            onClick={() => deleteConfirmId && handleDelete(deleteConfirmId)}
                            disabled={deleteAgentMutation.isPending}
                        >
                            {deleteAgentMutation.isPending ? 'Deleting...' : 'Delete'}
                        </Button>
                    </div>
                </DialogContent>
            </Dialog>
        </div>
    )
}
