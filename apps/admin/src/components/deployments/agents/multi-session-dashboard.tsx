import { useState, useMemo } from 'react'
import { ui } from '@everstacklabs/ui'
import { Iconify } from '@everstacklabs/ui/icons'
import { useNavigate } from '@tanstack/react-router'
import { SessionTile } from './session-tile'
import { useAgents } from '@/hooks/deployments/use-agents'

const { Button, Input, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, Tabs, TabsList, TabsTrigger } = ui

type SessionData = {
    id: string
    agentId: string
    agentName?: string
    status: string
    source?: string
    platformUserName?: string
    lastMessage?: string
    turnCount: number
    totalTokens: number
    updatedAt: string
}

export function MultiSessionDashboard() {
    const navigate = useNavigate()
    const { data: agents } = useAgents()

    const [statusFilter, setStatusFilter] = useState<string>('all')
    const [sourceFilter, setSourceFilter] = useState<string>('all')
    const [agentFilter, setAgentFilter] = useState<string>('all')
    const [searchQuery, setSearchQuery] = useState('')

    // For now this shows the UI structure
    const sessions: SessionData[] = []

    const filteredSessions = useMemo(() => {
        return sessions.filter((s) => {
            if (statusFilter !== 'all' && s.status !== statusFilter) return false
            if (sourceFilter !== 'all' && s.source !== sourceFilter) return false
            if (agentFilter !== 'all' && s.agentId !== agentFilter) return false
            if (searchQuery) {
                const q = searchQuery.toLowerCase()
                return (
                    s.agentName?.toLowerCase().includes(q) ||
                    s.platformUserName?.toLowerCase().includes(q) ||
                    s.lastMessage?.toLowerCase().includes(q)
                )
            }
            return true
        })
    }, [sessions, statusFilter, sourceFilter, agentFilter, searchQuery])

    const runningCount = sessions.filter((s) => s.status === 'running').length
    const waitingCount = sessions.filter((s) => s.status === 'waiting_for_input').length

    return (
        <div className="space-y-4">
            <div className="flex items-center justify-between">
                <div>
                    <h2 className="text-lg font-semibold">Live Sessions</h2>
                    <p className="text-sm text-muted-foreground">
                        {runningCount} running, {waitingCount} waiting for input
                    </p>
                </div>
                <Button
                    variant="outline"
                    size="sm"
                    onClick={() => navigate({ to: '/deployments/agents' })}
                >
                    <Iconify.Icon icon="lucide:list" className="mr-1.5 h-4 w-4" />
                    List View
                </Button>
            </div>

            {/* Filters */}
            <div className="flex flex-wrap items-center gap-2">
                <Input
                    placeholder="Search sessions..."
                    value={searchQuery}
                    onChange={(e) => setSearchQuery(e.target.value)}
                    className="w-64"
                />

                <Tabs value={statusFilter} onValueChange={setStatusFilter}>
                    <TabsList>
                        <TabsTrigger value="all">All</TabsTrigger>
                        <TabsTrigger value="running">Running</TabsTrigger>
                        <TabsTrigger value="waiting_for_input">Waiting</TabsTrigger>
                        <TabsTrigger value="completed">Completed</TabsTrigger>
                    </TabsList>
                </Tabs>

                <Select value={sourceFilter} onValueChange={setSourceFilter}>
                    <SelectTrigger className="w-[140px]">
                        <SelectValue placeholder="Source" />
                    </SelectTrigger>
                    <SelectContent>
                        <SelectItem value="all">All Sources</SelectItem>
                        <SelectItem value="admin_ui">Admin UI</SelectItem>
                        <SelectItem value="api">API</SelectItem>
                        <SelectItem value="discord">Discord</SelectItem>
                        <SelectItem value="slack">Slack</SelectItem>
                        <SelectItem value="telegram">Telegram</SelectItem>
                    </SelectContent>
                </Select>

                <Select value={agentFilter} onValueChange={setAgentFilter}>
                    <SelectTrigger className="w-[160px]">
                        <SelectValue placeholder="Agent" />
                    </SelectTrigger>
                    <SelectContent>
                        <SelectItem value="all">All Agents</SelectItem>
                        {agents?.map((a) => (
                            <SelectItem key={a.id} value={a.id}>
                                {a.name}
                            </SelectItem>
                        ))}
                    </SelectContent>
                </Select>
            </div>

            {/* Session Grid */}
            {filteredSessions.length === 0 ? (
                <div className="flex flex-col items-center justify-center rounded-lg border border-dashed py-16 text-muted-foreground">
                    <Iconify.Icon icon="lucide:activity" className="mb-3 h-8 w-8 opacity-40" />
                    <p className="text-sm">No active sessions</p>
                    <p className="text-xs">Sessions from channels and the admin UI will appear here</p>
                </div>
            ) : (
                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
                    {filteredSessions.map((session) => (
                        <SessionTile
                            key={session.id}
                            session={session}
                            onClick={() =>
                                navigate({
                                    to: '/deployments/agents/sessions/$sessionId',
                                    params: { sessionId: session.id },
                                })
                            }
                        />
                    ))}
                </div>
            )}
        </div>
    )
}
