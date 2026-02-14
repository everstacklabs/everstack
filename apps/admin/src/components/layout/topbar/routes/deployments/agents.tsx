import { useState } from 'react'
import { Link, useLocation, useNavigate } from '@tanstack/react-router'
import { Button } from '@everstack/ui/components'
import { type ActionGroup } from '@/components/layout/topbar/types'
import { useAgent, useCreateSession } from '@/hooks/deployments/use-agents'
import { AgentFormDialog } from '@/components/deployments/agents'

function AgentBreadcrumb() {
    const { pathname } = useLocation()
    const segments = pathname.split('/').filter(Boolean)
    // pathname: /deployments/agents/{agentId}
    // segments: ['gateway', 'agents', '{agentId}']
    const agentId = segments.length > 2 ? segments[2] : ''

    const { data: agent, isLoading } = useAgent(agentId)

    return (
        <div className="flex items-center gap-1.5">
            <Link to="/deployments/agents" className="text-sm font-normal text-brand-main-300 hover:text-white/80 transition-colors">
                Agents
            </Link>
            {agentId && (
                <>
                    <span className="text-brand-main-400 text-sm">/</span>
                    {isLoading ? (
                        <span className="inline-block h-4 w-24 rounded bg-white/10 animate-pulse" />
                    ) : (
                        <span className="text-sm text-white font-normal">
                            {agent?.name ?? agentId}
                        </span>
                    )}
                </>
            )}
        </div>
    )
}

function SessionBreadcrumb() {
    const { pathname } = useLocation()
    const segments = pathname.split('/').filter(Boolean)
    // pathname: /deployments/agents/sessions/{sessionId}
    // segments: ['gateway', 'agents', 'sessions', '{sessionId}']
    const sessionId = segments.length > 3 ? segments[3] : ''

    return (
        <div className="flex items-center gap-1.5">
            <Link to="/deployments/agents" className="text-sm text-brand-main-300 hover:text-white/80 transition-colors font-normal">
                Agents
            </Link>
            <span className="text-brand-main-400 text-sm">/</span>
            <Link to="/deployments/agents" search={{ tab: 'sessions' }} className="text-sm text-brand-main-300 font-normal hover:text-white/80 transition-colors">
                Sessions
            </Link>
            {sessionId && (
                <>
                    <span className="text-brand-main-400 text-sm">/</span>
                    <span className="text-sm text-white font-normal font-mono">
                        {sessionId}
                    </span>
                </>
            )}
        </div>
    )
}

export const DeploymentsAgentsActions: ActionGroup[] = [
    {
        title: 'Agents',
        actions: [
            {
                type: 'button',
                key: 'create-agent',
                label: 'Create Agent',
                variant: 'default',
                onClick: (setDialogOpen: (open: boolean) => void) => () => setDialogOpen(true),
            }
        ]
    }
]

function NewSessionButton() {
    const { pathname } = useLocation()
    const agentId = pathname.split('/').filter(Boolean)[2] ?? ''
    const { data: agent } = useAgent(agentId)
    const createSessionMutation = useCreateSession()
    const navigate = useNavigate()

    const handleNewSession = () => {
        createSessionMutation.mutate(
            { agentId },
            {
                onSuccess: (response) => {
                    const newSessionId = response.session?.id
                    if (newSessionId) {
                        navigate({ to: '/deployments/agents/sessions/$sessionId', params: { sessionId: newSessionId } })
                    }
                },
            },
        )
    }

    return (
        <Button
            variant="default"
            onClick={handleNewSession}
            disabled={createSessionMutation.isPending || !agent?.enabled}
        >
            {createSessionMutation.isPending ? 'Creating...' : 'New Session'}
        </Button>
    )
}

function EditAgentButton() {
    const { pathname } = useLocation()
    const agentId = pathname.split('/').filter(Boolean)[2] ?? ''
    const { data: agent } = useAgent(agentId)
    const [editOpen, setEditOpen] = useState(false)

    return (
        <>
            <Button variant="outline" onClick={() => setEditOpen(true)} disabled={!agent}>
                Edit
            </Button>
            {agent && (
                <AgentFormDialog
                    open={editOpen}
                    onOpenChange={setEditOpen}
                    agent={agent}
                />
            )}
        </>
    )
}

export const DeploymentsAgentsDetailActions: ActionGroup[] = [
    {
        title: <AgentBreadcrumb />,
    },
    {
        actions: [
            {
                type: 'custom',
                key: 'edit-agent',
                label: 'Edit',
                component: EditAgentButton,
            },
            {
                type: 'custom',
                key: 'new-session',
                label: 'New Session',
                component: NewSessionButton,
            },
        ],
    },
]

export const DeploymentsAgentsSessionDetailActions: ActionGroup[] = [
    {
        title: <SessionBreadcrumb />,
    }
]
