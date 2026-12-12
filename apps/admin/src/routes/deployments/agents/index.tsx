import { ListError } from '@/components/layout/shell/list-error'
import { createFileRoute } from '@tanstack/react-router'
import { useEffect, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useAgents, useSessions } from '@/hooks/deployments/use-agents'
import {
  AgentList,
  AgentFormDialog,
  SessionsList,
  HitlReviewQueue,
  AgentWorkspace,
} from '@/components/deployments/agents'
import { ui } from '@everstack/ui'
import { SkelRows } from '@everstack/ui/rows'
import type { AgentDefinition } from '@/server/agents'
import type { SessionRuntime } from '@/components/deployments/agents/sessions-list'
import { z } from 'zod'
import {
  OpenAIStartSessionDialog,
  useOpenAIAgentsScope,
} from '@/components/deployments/agents/openai-start-session-dialog'
import { openAIRequest, type OpenAISession } from '@/server/openai-agents'
import { OpenAIPendingApprovals } from '@/components/deployments/agents/openai-pending-approvals'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageViews } from '@/components/layout/shell/page-views'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { replayMask } from '@/lib/replay-privacy'
import {
  FilterMenu,
  PrimaryAction,
  ToolbarSearch,
  type FilterDimension,
} from '@/components/layout/shell/toolbar-controls'
import { usePermissions } from '@/hooks/auth'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'

const CREATE_TABS = [
  'basics',
  'tools',
  'mcp',
  'behavior',
  'sandbox',
  'memory',
  'skills',
  'identity',
  'peers',
] as const

const AGENT_VIEWS = ['agents', 'runtime', 'sessions', 'approvals'] as const
type AgentView = (typeof AGENT_VIEWS)[number]

const agentsSearchSchema = z.object({
  tab: z
    .enum([...AGENT_VIEWS, 'openai'])
    .optional()
    .default('agents'),
  // `mode` is the runtime filter; older links say mode=all.
  mode: z.enum(['all', 'ephemeral', 'persistent']).optional().default('all'),
  role: z.enum(['primary', 'subagent']).optional().catch(undefined),
  hidden: z.enum(['shown']).optional().catch(undefined),
  search: z.string().optional(),
  runtime: z.enum(['everstack', 'openai']).optional().catch(undefined),
  createTab: z.enum(CREATE_TABS).optional(),
})

/** Only the view is remembered; search and filters are one-offs. */
const MEMORY_KEYS = ['tab'] as const

export const Route = createFileRoute('/deployments/agents/')({
  component: AgentsPage,
  validateSearch: agentsSearchSchema,
  beforeLoad: restorePageMemory('agents', MEMORY_KEYS, (s) => agentsSearchSchema.safeParse(s).success),
})

function AgentsPage() {
  const search = Route.useSearch()
  const { tab, mode, role, hidden, createTab, runtime: sessionRuntime } = search
  const navigate = Route.useNavigate()
  const { can } = usePermissions()
  const canCreate = can('resource:create')
  const view: AgentView = tab === 'openai' ? 'sessions' : tab
  const runtime = mode === 'all' ? undefined : mode
  const [editingAgent, setEditingAgent] = useState<AgentDefinition | null>(null)
  const [startSessionOpen, setStartSessionOpen] = useState(false)
  const allAgents = useAgents()
  useRememberPage('agents', { tab: view }, MEMORY_KEYS)

  useEffect(() => {
    if (tab === 'openai')
      navigate({ replace: true, search: (prev) => ({ ...prev, tab: 'sessions' }) })
  }, [navigate, tab])

  const openCreate = canCreate
    ? () => navigate({ search: (prev) => ({ ...prev, createTab: 'basics' }), replace: true })
    : undefined

  const filters: FilterDimension[] = [
    {
      key: 'runtime',
      label: 'Runtime',
      value: runtime,
      options: [
        { value: 'ephemeral', label: 'On demand' },
        { value: 'persistent', label: 'Persistent' },
      ],
      onChange: (value) =>
        navigate({
          search: (prev) => ({ ...prev, mode: (value as 'ephemeral' | 'persistent' | undefined) ?? 'all' }),
          replace: true,
        }),
    },
    {
      key: 'role',
      label: 'Role',
      value: role,
      options: [
        { value: 'primary', label: 'Primary' },
        { value: 'subagent', label: 'Subagent' },
      ],
      onChange: (value) =>
        navigate({
          search: (prev) => ({ ...prev, role: value as 'primary' | 'subagent' | undefined }),
          replace: true,
        }),
    },
    {
      key: 'hidden',
      label: 'Hidden agents',
      value: hidden,
      options: [{ value: 'shown', label: 'Shown' }],
      onChange: (value) =>
        navigate({
          search: (prev) => ({ ...prev, hidden: value as 'shown' | undefined }),
          replace: true,
        }),
    },
  ]

  const sessionFilters: FilterDimension[] = [
    {
      key: 'runtime',
      label: 'Runtime',
      value: sessionRuntime,
      options: [
        { value: 'everstack', label: 'Everstack' },
        { value: 'openai', label: 'OpenAI' },
      ],
      onChange: (value) =>
        navigate({
          search: (prev) => ({ ...prev, runtime: value as 'everstack' | 'openai' | undefined }),
          replace: true,
        }),
    },
  ]

  const clearFilters = (keepSearch = false) =>
    navigate({
      search: (prev) => ({
        ...prev,
        search: keepSearch ? prev.search : undefined,
        mode: 'all',
        role: undefined,
        hidden: undefined,
      }),
      replace: true,
    })

  const hasAgents = (allAgents.data?.length ?? 0) > 0

  return (
    <div className="flex h-full w-full flex-col">
      <PageToolbar>
        <PageViews<AgentView>
          label="Agent views"
          value={view}
          onChange={(value) => navigate({ search: { tab: value, mode: 'all' }, replace: true })}
          tabs={[
            { key: 'agents', label: 'Agents', count: allAgents.data?.length },
            { key: 'runtime', label: 'Runtime' },
            { key: 'sessions', label: 'Sessions' },
            { key: 'approvals', label: 'Approvals' },
          ]}
        />
      </PageToolbar>
      <PageTabsTrailing>
        <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
          {/* Filter stays even with no agents listed: hidden agents are only
            reachable through it. */}
          {view === 'agents' && (hasAgents || !!search.search) && (
            <ToolbarSearch
              label="Search agents"
              placeholder="Search agents"
              compact
              value={search.search ?? ''}
              onChange={(q) => navigate({ search: (prev) => ({ ...prev, search: q || undefined }), replace: true })}
            />
          )}
          {view === 'agents' && (
            <FilterMenu compact dimensions={filters} onClearAll={() => clearFilters(true)} />
          )}
          {view === 'agents' && openCreate && <PrimaryAction compact label="New agent" className="h-7" onClick={openCreate} />}
          {view === 'sessions' && <FilterMenu compact dimensions={sessionFilters} />}
          {view === 'sessions' && (
            <PrimaryAction compact label="Start session" className="h-7" onClick={() => setStartSessionOpen(true)} />
          )}
        </div>
      </PageTabsTrailing>

      <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
        {view === 'agents' && (
          <AgentList
            onEdit={setEditingAgent}
            onCreate={openCreate}
            onClearFilters={() => clearFilters()}
            search={search.search}
            role={role}
            runtime={runtime}
            includeHidden={hidden === 'shown'}
          />
        )}
        {view === 'runtime' && <AgentWorkspace />}
        {view === 'sessions' && (
          <SessionsView
            runtime={sessionRuntime ?? 'all'}
            onShowAll={() => sessionFilters[0].onChange(undefined)}
            startOpen={startSessionOpen}
            onStartOpenChange={setStartSessionOpen}
            onPickEverstack={() => navigate({ search: { tab: 'agents', mode: 'all' } })}
          />
        )}
        {view === 'approvals' && (
          <>
            <OpenAIPendingApprovals />
            <div className="min-h-0 flex-1">
              <HitlReviewQueue />
            </div>
          </>
        )}
      </div>

      {/* Create: opened by New agent or a link that carries ?createTab. */}
      <AgentFormDialog
        open={createTab !== undefined}
        onOpenChange={(open) =>
          navigate({
            search: (prev) => ({ ...prev, createTab: open ? (prev.createTab ?? 'basics') : undefined }),
            replace: true,
          })
        }
        activeTab={createTab}
        onActiveTabChange={(next) =>
          navigate({
            search: (prev) => ({ ...prev, createTab: next as (typeof CREATE_TABS)[number] }),
            replace: true,
          })
        }
      />
      <AgentFormDialog
        open={editingAgent !== null}
        onOpenChange={(open) => !open && setEditingAgent(null)}
        agent={editingAgent}
      />
    </div>
  )
}

function SessionsView({
  runtime,
  onShowAll,
  startOpen,
  onStartOpenChange,
  onPickEverstack,
}: {
  runtime: SessionRuntime
  onShowAll: () => void
  startOpen: boolean
  onStartOpenChange: (open: boolean) => void
  onPickEverstack: () => void
}) {
  const navigate = Route.useNavigate()
  const { authenticated, scope } = useOpenAIAgentsScope()
  const [openAIFormOpen, setOpenAIFormOpen] = useState(false)
  const { data: sessions = [], isLoading, error, refetch } = useSessions()
  const openAI = useQuery({
    queryKey: ['openai-agents', scope, 'sessions'],
    queryFn: () => openAIRequest<{ data: OpenAISession[] }>('/sessions'),
    enabled: authenticated,
    refetchInterval: 5000,
    retry: false,
  })

  return (
    <div className="flex h-full min-h-0 flex-col">
      {error && (
        <ListError title="Couldn't load Everstack sessions" error={error} onRetry={refetch} />
      )}
      {openAI.error && (
        <div role="alert" className="shrink-0 px-4 py-2 text-xs text-warning es-rule-b">
          OpenAI sessions are unavailable right now. Everstack sessions are still shown.
        </div>
      )}
      {isLoading ? (
        <SkelRows count={5} label="Loading sessions" lead="dot" lines={1} meta trail="icon" flush className="es-rule-b" />
      ) : (
        <SessionsList sessions={sessions} openAISessions={openAI.data?.data ?? []} runtime={runtime} onShowAll={onShowAll} />
      )}
      <ui.Dialog open={startOpen} onOpenChange={onStartOpenChange}>
        <ui.DialogContent className="sm:max-w-lg">
          <ui.DialogHeader>
            <ui.DialogTitle>Start a session</ui.DialogTitle>
            <ui.DialogDescription>
              Choose who runs the agent. Every session shows up here either way.
            </ui.DialogDescription>
          </ui.DialogHeader>
          <div className="grid gap-2 sm:grid-cols-2">
            <RuntimeChoice
              title="Everstack agent"
              onSelect={() => {
                onStartOpenChange(false)
                onPickEverstack()
              }}
            >
              A saved agent with Everstack tools, memory, skills and lifecycle.
            </RuntimeChoice>
            <RuntimeChoice
              title="OpenAI Agents API"
              onSelect={() => {
                onStartOpenChange(false)
                setOpenAIFormOpen(true)
              }}
            >
              An OpenAI-managed session, with Everstack compute and tools if you want them.
            </RuntimeChoice>
          </div>
        </ui.DialogContent>
      </ui.Dialog>
      <OpenAIStartSessionDialog
        open={openAIFormOpen}
        onOpenChange={setOpenAIFormOpen}
        onCreated={(session) =>
          navigate({
            to: '/deployments/agents/openai-sessions/$sessionId',
            params: { sessionId: session.id },
          })
        }
      />
    </div>
  )
}

function RuntimeChoice({
  title,
  children,
  onSelect,
}: {
  title: string
  children: string
  onSelect: () => void
}) {
  return (
    <button
      type="button"
      onClick={onSelect}
      className="rounded-lg bg-[var(--es-control-bg)] p-3 text-left shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)] outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
    >
      <span className="block text-sm font-medium text-brand-main-50">{title}</span>
      <span className="mt-1 block text-xs text-brand-main-400">{children}</span>
    </button>
  )
}
