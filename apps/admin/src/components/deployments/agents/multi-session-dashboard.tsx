import { useEffect, useMemo, useState } from 'react'
import { ui } from '@everstack/ui'
import { Button, Loader } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { toDate } from '@everstack/client'
import { SessionTile } from './session-tile'
import { useAgents, useSessions } from '@/hooks/deployments/use-agents'
import { SessionStatus } from '@/server/agents'
import { useNavigate } from '@tanstack/react-router'

const {
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Tabs,
  TabsList,
  TabsTrigger,
} = ui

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

const STATUS_NAMES: Record<number, string> = {
  [SessionStatus.CREATED]: 'created',
  [SessionStatus.RUNNING]: 'running',
  [SessionStatus.WAITING_FOR_INPUT]: 'waiting_for_input',
  [SessionStatus.WAITING_FOR_APPROVAL]: 'waiting_for_approval',
  [SessionStatus.COMPLETED]: 'completed',
  [SessionStatus.FAILED]: 'failed',
  [SessionStatus.CANCELLED]: 'cancelled',
  [SessionStatus.HIBERNATED]: 'hibernated',
}

function metadataString(
  metadata: unknown,
  ...keys: string[]
): string | undefined {
  if (!metadata || typeof metadata !== 'object' || Array.isArray(metadata)) {
    return undefined
  }
  const record = metadata as Record<string, unknown>
  for (const key of keys) {
    if (typeof record[key] === 'string' && record[key]) {
      return record[key]
    }
  }
  return undefined
}

function isWaiting(status: string): boolean {
  return status === 'waiting_for_input' || status === 'waiting_for_approval'
}

export function MultiSessionDashboard() {
  const navigate = useNavigate()
  const { data: agents = [] } = useAgents()
  const {
    data: rawSessions = [],
    isLoading,
    isFetching,
    error,
    refetch,
  } = useSessions({ limit: 100 })

  const [statusFilter, setStatusFilter] = useState('all')
  const [sourceFilter, setSourceFilter] = useState('all')
  const [agentFilter, setAgentFilter] = useState('all')
  const [searchQuery, setSearchQuery] = useState('')

  useEffect(() => {
    const timer = window.setInterval(() => {
      void refetch()
    }, 5_000)
    return () => window.clearInterval(timer)
  }, [refetch])

  const agentNames = useMemo(
    () => new Map(agents.map((agent) => [agent.id, agent.name])),
    [agents],
  )

  const sessions = useMemo<SessionData[]>(
    () =>
      rawSessions
        .map((session) => ({
          id: session.id,
          agentId: session.agentId,
          agentName: agentNames.get(session.agentId),
          status: STATUS_NAMES[session.status] ?? 'unknown',
          source:
            metadataString(session.metadata, 'source', 'channel') ?? 'admin_ui',
          platformUserName: metadataString(
            session.metadata,
            'platform_user_name',
            'platformUserName',
            'user_name',
          ),
          lastMessage: session.summary || undefined,
          turnCount: session.turnCount,
          totalTokens: session.totalTokens,
          updatedAt:
            toDate(session.updatedAt)?.toISOString() ??
            toDate(session.createdAt)?.toISOString() ??
            new Date(0).toISOString(),
        }))
        .sort(
          (left, right) =>
            new Date(right.updatedAt).getTime() -
            new Date(left.updatedAt).getTime(),
        ),
    [agentNames, rawSessions],
  )

  const filteredSessions = useMemo(() => {
    const query = searchQuery.trim().toLowerCase()
    return sessions.filter((session) => {
      if (
        statusFilter !== 'all' &&
        (statusFilter === 'waiting'
          ? !isWaiting(session.status)
          : session.status !== statusFilter)
      ) {
        return false
      }
      if (sourceFilter !== 'all' && session.source !== sourceFilter) {
        return false
      }
      if (agentFilter !== 'all' && session.agentId !== agentFilter) {
        return false
      }
      if (!query) return true
      return (
        session.agentName?.toLowerCase().includes(query) ||
        session.platformUserName?.toLowerCase().includes(query) ||
        session.lastMessage?.toLowerCase().includes(query) ||
        session.id.toLowerCase().includes(query)
      )
    })
  }, [agentFilter, searchQuery, sessions, sourceFilter, statusFilter])

  const runningCount = sessions.filter(
    (session) => session.status === 'running',
  ).length
  const waitingCount = sessions.filter((session) =>
    isWaiting(session.status),
  ).length

  if (isLoading) {
    return (
      <div className="flex h-full items-center justify-center text-white/70 light:text-black/70">
        <Loader loaderText="Loading runtime sessions..." />
      </div>
    )
  }

  if (error) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 px-6 text-center">
        <Iconify.Icon
          icon="lucide:triangle-alert"
          className="size-6 text-red-300 light:text-red-600"
        />
        <div>
          <p className="text-sm font-medium text-white light:text-brand-main-50">
            Runtime sessions could not be loaded
          </p>
          <p className="mt-1 text-xs text-white/45 light:text-black/45">
            {error.message}
          </p>
        </div>
        <Button variant="outline" size="sm" onClick={() => refetch()}>
          Try again
        </Button>
      </div>
    )
  }

  return (
    <div className="flex h-full min-h-0 flex-col overflow-hidden">
      <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-brand-main-800/40 bg-brand-main-900/20 px-3 py-2">
        <div className="relative min-w-[220px] flex-1 sm:max-w-xs">
          <Iconify.Icon
            icon="lucide:search"
            className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-white/35 light:text-black/35"
          />
          <Input
            placeholder="Search sessions"
            value={searchQuery}
            onChange={(event) => setSearchQuery(event.target.value)}
            className="h-8 border-brand-main-700 bg-brand-main-900/60 pl-8 text-xs"
          />
        </div>

        <Tabs value={statusFilter} onValueChange={setStatusFilter}>
          <TabsList className="h-8 gap-0.5 border border-brand-main-700 bg-brand-main-900/60 p-0.5">
            <TabsTrigger value="all" className="h-6 px-2 text-[11px]">
              All
            </TabsTrigger>
            <TabsTrigger value="running" className="h-6 px-2 text-[11px]">
              Running
            </TabsTrigger>
            <TabsTrigger value="waiting" className="h-6 px-2 text-[11px]">
              Waiting
            </TabsTrigger>
            <TabsTrigger value="completed" className="h-6 px-2 text-[11px]">
              Completed
            </TabsTrigger>
          </TabsList>
        </Tabs>

        <Select value={sourceFilter} onValueChange={setSourceFilter}>
          <SelectTrigger className="h-8 w-[132px] bg-brand-main-900/60 text-xs">
            <SelectValue placeholder="Source" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">All sources</SelectItem>
            <SelectItem value="admin_ui">Admin UI</SelectItem>
            <SelectItem value="api">API</SelectItem>
            <SelectItem value="discord">Discord</SelectItem>
            <SelectItem value="slack">Slack</SelectItem>
            <SelectItem value="telegram">Telegram</SelectItem>
          </SelectContent>
        </Select>

        <Select value={agentFilter} onValueChange={setAgentFilter}>
          <SelectTrigger className="h-8 w-[160px] bg-brand-main-900/60 text-xs">
            <SelectValue placeholder="Agent" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">All agents</SelectItem>
            {agents.map((agent) => (
              <SelectItem key={agent.id} value={agent.id}>
                {agent.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>

        <div className="ml-auto flex items-center gap-2 text-[11px] text-white/45 light:text-black/45">
          <span>{runningCount} running</span>
          <span className="h-3 w-px bg-brand-main-700" />
          <span>{waitingCount} waiting</span>
          <Button
            variant="outline"
            size="sm"
            className="h-8 px-2.5"
            disabled={isFetching}
            onClick={() => refetch()}
          >
            <Iconify.Icon
              icon="lucide:refresh-cw"
              className={`size-3.5 ${isFetching ? 'animate-spin' : ''}`}
            />
          </Button>
        </div>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto p-3">
        {filteredSessions.length === 0 ? (
          <div className="flex h-full min-h-[280px] flex-col items-center justify-center text-center">
            <div className="mb-4 flex size-11 items-center justify-center rounded border border-brand-main-600 bg-brand-main-800/80 text-brand-secondary-300">
              <Iconify.Icon icon="lucide:activity" className="size-5" />
            </div>
            <p className="text-sm font-medium text-white light:text-brand-main-50">
              {sessions.length === 0
                ? 'No runtime sessions yet'
                : 'No sessions match these filters'}
            </p>
            <p className="mt-1 max-w-sm text-xs text-white/45 light:text-black/45">
              Active and recent sessions from the Admin UI, API, and connected
              channels appear here automatically.
            </p>
          </div>
        ) : (
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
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
    </div>
  )
}
