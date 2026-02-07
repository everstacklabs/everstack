import { Plus } from '@everstack/ui/icons'
import { Link, useLocation } from '@tanstack/react-router'
import { type ActionGroup } from '@/components/layout/topbar/types'
import { useAgent } from '@/hooks/deployments/use-agents'

function AgentBreadcrumb() {
    const { pathname } = useLocation()
    const segments = pathname.split('/').filter(Boolean)
    // pathname: /deployments/agents/{agentId}
    // segments: ['gateway', 'agents', '{agentId}']
    const agentId = segments.length > 2 ? segments[2] : ''

    const { data: agent, isLoading } = useAgent(agentId)

    return (
        <div className="flex items-center gap-1.5">
            <Link to="/deployments/agents" className="text-lg font-semibold text-white hover:text-white/80 transition-colors">
                Agents
            </Link>
            {agentId && (
                <>
                    <span className="text-white/30 text-lg">/</span>
                    {isLoading ? (
                        <span className="inline-block h-4 w-24 rounded bg-white/10 animate-pulse" />
                    ) : (
                        <span className="text-sm text-white/50 font-normal">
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
            <Link to="/deployments/agents" className="text-lg font-semibold text-white hover:text-white/80 transition-colors">
                Agents
            </Link>
            <span className="text-white/30 text-lg">/</span>
            <Link to="/deployments/agents" search={{ tab: 'sessions' }} className="text-sm text-white/50 font-normal hover:text-white/80 transition-colors">
                Sessions
            </Link>
            {sessionId && (
                <>
                    <span className="text-white/30 text-lg">/</span>
                    <span className="text-sm text-white/50 font-normal font-mono">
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
                icon: Plus,
                variant: 'default',
                onClick: (setDialogOpen: (open: boolean) => void) => () => setDialogOpen(true),
            }
        ]
    }
]

export const DeploymentsAgentsDetailActions: ActionGroup[] = [
    {
        title: <AgentBreadcrumb />,
    }
]

export const DeploymentsAgentsSessionDetailActions: ActionGroup[] = [
    {
        title: <SessionBreadcrumb />,
    }
]
