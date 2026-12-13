import { MessagesSquare } from 'lucide-react'
import { useMemo } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { useAgents, useCancelSession } from '@/hooks/deployments/use-agents'
import type { AgentSession } from '@/server/agents'
import { SessionStatus } from '@/server/agents'
import type { OpenAISession } from '@/server/openai-agents'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { toast } from '@everstack/ui/components'
import { formatRelativeTime, formatTimestamp } from '@everstack/utils/functions/datetime'
import { PlatformSourceBadge } from '@/components/deployments/channels/channel-status-badge'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { StateWord } from '@/components/deployments/sandbox/status-line'
import type { SandboxTone } from '@/components/deployments/sandbox/sandbox-model'
import { replayMask } from '@/lib/replay-privacy'

export type SessionRow =
  | { runtime: 'everstack'; id: string; native: AgentSession; created: number }
  | { runtime: 'openai'; id: string; openai: OpenAISession; created: number }

export type SessionRuntime = 'all' | SessionRow['runtime']

type SessionState = { label: string; tone: SandboxTone; busy?: boolean }

const nativeStatus: Record<number, SessionState> = {
  [SessionStatus.CREATED]: { label: 'Created', tone: 'idle' },
  [SessionStatus.RUNNING]: { label: 'Running', tone: 'ok', busy: true },
  [SessionStatus.WAITING_FOR_INPUT]: { label: 'Waiting', tone: 'warn' },
  [SessionStatus.WAITING_FOR_APPROVAL]: { label: 'Needs approval', tone: 'warn' },
  [SessionStatus.COMPLETED]: { label: 'Completed', tone: 'ok' },
  [SessionStatus.FAILED]: { label: 'Failed', tone: 'bad' },
  [SessionStatus.CANCELLED]: { label: 'Cancelled', tone: 'idle' },
}

// Exact upstream values; the set is open-ended (the gateway stores what
// OpenAI reports), so anything unknown reads as a plain, still word.
const OPENAI_STATUS: Record<string, Omit<SessionState, 'label'>> = {
  idle: { tone: 'idle' },
  running: { tone: 'ok', busy: true },
  in_progress: { tone: 'ok', busy: true },
  queued: { tone: 'warn', busy: true },
  pending: { tone: 'warn', busy: true },
  creating: { tone: 'warn', busy: true },
  recovery_pending: { tone: 'warn', busy: true },
  requires_action: { tone: 'warn' },
  completed: { tone: 'ok' },
  failed: { tone: 'bad' },
  error: { tone: 'bad' },
  expired: { tone: 'bad' },
  incomplete: { tone: 'warn' },
  cancelled: { tone: 'idle' },
  canceled: { tone: 'idle' },
  stopped: { tone: 'idle' },
  terminated: { tone: 'idle' },
  deleted: { tone: 'idle' },
}

function openAIStatus(status: string): SessionState {
  const label = status.replaceAll('_', ' ')
  const word = label.charAt(0).toUpperCase() + label.slice(1)
  const known = OPENAI_STATUS[status]
  return known ? { label: word, ...known } : { label: word, tone: 'idle' }
}

export function SessionsList({
  sessions,
  openAISessions = [],
  runtime = 'all',
  onShowAll,
}: {
  sessions: AgentSession[]
  openAISessions?: OpenAISession[]
  /** Which runtime's sessions to list; the page's Runtime filter sets it. */
  runtime?: SessionRuntime
  /** Clears the runtime filter, offered when it hides every session. */
  onShowAll?: () => void
}) {
  const cancelMutation = useCancelSession()
  const { data: agents = [] } = useAgents()
  const navigate = useNavigate()
  const names = useMemo(
    () => new Map(agents.map((agent) => [agent.id, agent.name])),
    [agents],
  )
  const rows = useMemo(
    () => buildSessionRows(sessions, openAISessions),
    [openAISessions, sessions],
  )
  const visibleRows = filterSessionRows(rows, runtime)
  const cancel = async (event: React.MouseEvent, id: string) => {
    event.stopPropagation()
    try {
      await cancelMutation.mutateAsync(id)
      toast.success('Session cancelled')
    } catch {
      toast.error('Failed to cancel session')
    }
  }
  const columns: ColumnConfig<SessionRow>[] = [
    {
      id: 'status',
      header: 'State',
      width: 150,
      minWidth: 124,
      render: (row) => {
        const state =
          row.runtime === 'openai'
            ? openAIStatus(row.openai.status)
            : (nativeStatus[row.native.status] ?? { label: 'Unknown', tone: 'idle' as const })
        return (
          <StateWord tone={state.tone} busy={state.busy} className="text-sm">
            {state.label}
          </StateWord>
        )
      },
    },
    {
      id: 'agent',
      header: 'Agent or model',
      sizing: 'fluid',
      minWidth: 180,
      render: (row) => (
        <div className="flex min-w-0 items-center gap-2.5">
          <span className="truncate text-sm font-medium text-brand-main-50" {...replayMask}>
            {row.runtime === 'openai'
              ? row.openai.model
              : (names.get(row.native.agentId) ?? `${row.native.agentId.slice(0, 12)}...`)}
          </span>
          <span className="shrink-0 font-mono text-xs text-brand-main-450">{row.id.slice(0, 12)}</span>
        </div>
      ),
    },
    {
      id: 'runtime',
      header: 'Runtime',
      width: 110,
      minWidth: 96,
      render: (row) => (
        <span className="text-brand-main-200">{row.runtime === 'openai' ? 'OpenAI' : 'Everstack'}</span>
      ),
    },
    {
      id: 'source',
      header: 'Source',
      width: 120,
      minWidth: 96,
      render: (row) =>
        row.runtime === 'openai' ? (
          <span className="text-brand-main-200">Agents API</span>
        ) : (
          <PlatformSourceBadge
            source={(row.native as AgentSession & { source?: string }).source ?? 'admin_ui'}
          />
        ),
    },
    {
      id: 'activity',
      header: 'Activity',
      width: 110,
      minWidth: 96,
      render: (row) => (
        <span className="text-brand-main-200">
          {row.runtime === 'openai'
            ? row.openai.environment.type === 'self_hosted'
              ? 'Sandbox'
              : 'No sandbox'
            : `${row.native.turnCount} ${row.native.turnCount === 1 ? 'turn' : 'turns'}`}
        </span>
      ),
    },
    {
      id: 'tokens',
      header: 'Tokens',
      width: 100,
      minWidth: 84,
      render: (row) =>
        row.runtime === 'everstack' ? (
          <span className="tabular-nums text-brand-main-200">{row.native.totalTokens.toLocaleString()}</span>
        ) : (
          <span className="text-brand-main-450">Not reported</span>
        ),
    },
    {
      id: 'created',
      header: 'Created',
      width: 120,
      minWidth: 104,
      render: (row) => {
        const at = row.runtime === 'openai' ? row.openai.created_at : row.native.createdAt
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
      width: 88,
      minWidth: 88,
      maxWidth: 88,
      resizable: false,
      render: (row) => {
        if (
          row.runtime === 'openai' ||
          ![
            SessionStatus.RUNNING,
            SessionStatus.WAITING_FOR_INPUT,
            SessionStatus.WAITING_FOR_APPROVAL,
          ].includes(row.native.status)
        )
          return null
        return (
          <div data-row-actions className="flex justify-end">
            <button
              type="button"
              className={QUIET_BUTTON}
              onClick={(event) => cancel(event, row.id)}
              disabled={cancelMutation.isPending}
            >
              Cancel
            </button>
          </div>
        )
      },
    },
  ]

  if (rows.length === 0) {
    return (
      <ListEmpty icon={MessagesSquare} title="No sessions yet">
        Every chat, scheduled run and API call to an agent starts a session, and each one is listed here.
      </ListEmpty>
    )
  }

  if (visibleRows.length === 0) {
    return (
      <ListEmpty
        icon={MessagesSquare}
        title={runtime === 'openai' ? 'No OpenAI sessions' : 'No Everstack sessions'}
        action={
          onShowAll && (
            <button type="button" className={QUIET_BUTTON} onClick={onShowAll}>
              Show every runtime
            </button>
          )
        }
      >
        There are sessions on the other runtime.
      </ListEmpty>
    )
  }

  return (
    <div className="flex h-full min-h-0 w-full flex-1 flex-col overflow-hidden">
      <ResponsiveTable
        tableId="deployments.agents.sessions"
        columns={columns}
        data={visibleRows}
        minTableWidth="100%"
        forceLeftAlign
        rowClassName="group min-h-11 cursor-pointer transition-colors hover:bg-[var(--es-hover)]"
        onRowClick={(row) => navigate(sessionDestination(row))}
        rowKey={(row) => `${row.runtime}:${row.id}`}
      />
    </div>
  )
}

export function buildSessionRows(
  sessions: AgentSession[],
  openAISessions: OpenAISession[],
): SessionRow[] {
  return [
    ...sessions.map(
      (native): SessionRow => ({
        runtime: 'everstack',
        id: native.id,
        native,
        created: native.createdAt?.seconds
          ? Number(native.createdAt.seconds) * 1000
          : 0,
      }),
    ),
    ...openAISessions.map(
      (openai): SessionRow => ({
        runtime: 'openai',
        id: openai.id,
        openai,
        created: openai.created_at ? Date.parse(openai.created_at) : 0,
      }),
    ),
  ].sort((a, b) => b.created - a.created)
}

export function sessionDestination(row: SessionRow) {
  return row.runtime === 'openai'
    ? {
        to: '/deployments/agents/openai-sessions/$sessionId' as const,
        params: { sessionId: row.id },
      }
    : {
        to: '/deployments/agents/sessions/$sessionId' as const,
        params: { sessionId: row.id },
      }
}

export function filterSessionRows(
  rows: SessionRow[],
  runtime: 'all' | SessionRow['runtime'],
) {
  return runtime === 'all'
    ? rows
    : rows.filter((row) => row.runtime === runtime)
}
