import { SkelRows } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import {
  createFileRoute,
  Link,
  Outlet,
  useMatchRoute,
} from '@tanstack/react-router'
import {
  useAgent,
  useSession_,
  useCompleteSession,
} from '@/hooks/deployments/use-agents'
import { useAgentChatSession } from '@/hooks/deployments/use-agent-chat-session'
import { useAgentLifecycleStream } from '@/hooks/deployments/use-agent-lifecycle-stream'
import { useAgentSessionStore } from '@/stores/agent-session-store'
import {
  AgentLifecycleMode,
  AgentLifecycleStatus,
  SessionStatus,
} from '@/server/agents'
import { ChatSessionSwitcher } from '@/components/deployments/agents/chat-session-switcher'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { getSandboxInstance } from '@/server/sandbox'
import { useSession } from '@/hooks/auth/use-auth'
import {
  AlertTriangle,
  Moon,
  RefreshCw,
  Terminal,
  Box,
  Workflow,
} from 'lucide-react'
import { useSidePanelStore } from '@/stores/side-panel-store'
import { Button } from '@everstack/ui/components'
import { Spinner, StateWord } from '@/components/deployments/sandbox/status-line'
import {
  QUIET_BUTTON,
  QuietIconButton,
  ToolbarDivider,
} from '@/components/layout/shell/toolbar-controls'
import { useLicenseStatus } from '@/hooks/license/use-license-status'
import { getCloudBillingUrl, isCloudManaged } from '@/lib/cloud-mode'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { usePermissions } from '@/hooks/auth'
import { AgentFormDialog } from '@/components/deployments/agents'
import { requestAgentSessionJsonDownload } from '@/components/deployments/agents/session-json-export-events'
import { Download } from '@everstack/ui/icons'
import type { AgentDefinition } from '@/server/agents'

export const Route = createFileRoute('/deployments/agents/$agentId')({
  component: AgentDetailLayout,
})

// A session's state as a word. Colour only where someone must act
// (waiting on input or approval, failed); the rest stay neutral.
const STATUS_WORD: Record<number, { label: string; tone: 'ok' | 'warn' | 'bad' | 'idle'; busy?: boolean }> = {
  [SessionStatus.CREATED]: { label: 'Created', tone: 'idle' },
  [SessionStatus.RUNNING]: { label: 'Running', tone: 'idle', busy: true },
  [SessionStatus.WAITING_FOR_INPUT]: { label: 'Waiting', tone: 'warn' },
  [SessionStatus.WAITING_FOR_APPROVAL]: { label: 'Approval', tone: 'warn' },
  [SessionStatus.COMPLETED]: { label: 'Completed', tone: 'idle' },
  [SessionStatus.FAILED]: { label: 'Failed', tone: 'bad' },
  [SessionStatus.CANCELLED]: { label: 'Cancelled', tone: 'idle' },
}

// ── Sandbox health state for persistent agents ──────────────────────

type SandboxHealthState =
  | { status: 'healthy' }
  | { status: 'loading'; message?: string }
  | { status: 'reconnecting'; message: string }
  | { status: 'paused'; message: string }
  | { status: 'sleeping'; message: string }
  | { status: 'waking'; message: string }
  | { status: 'failed'; message: string }
  | { status: 'terminated'; message: string }

const SANDBOX_PAUSED: SandboxHealthState = {
  status: 'paused',
  message:
    "This month's included sandbox hours are used up. Add credit to keep running.",
}

function useSandboxHealth(
  agent:
    | { sandboxId?: string; lifecycleStatus?: number; lifecycleMode?: number }
    | undefined,
): SandboxHealthState {
  const { data: session } = useSession()
  const orgId = session?.user?.organizations?.[0]?.id ?? ''

  const sandboxId = agent?.sandboxId
  const isPersistent = agent?.lifecycleMode === AgentLifecycleMode.PERSISTENT
  const lifecycleStatus = agent?.lifecycleStatus

  const { data: licenseData } = useLicenseStatus()
  const managedCloud = useMemo(() => isCloudManaged(), [])
  // Only meaningful once the license has loaded: the `?? false` default would
  // otherwise read as "paused" on the first render for everyone.
  const billingPaused =
    managedCloud &&
    licenseData !== undefined &&
    !(licenseData.license?.sandbox_billing_enabled ?? false)

  const {
    data: sandboxInstance,
    error: sandboxError,
    isLoading,
  } = useQuery({
    queryKey: ['sandbox-health', sandboxId],
    queryFn: () => getSandboxInstance(orgId, sandboxId!),
    enabled: isPersistent && !!sandboxId && !!orgId,
    refetchInterval: 30_000,
    retry: false,
    staleTime: 15_000,
  })

  if (!isPersistent) return { status: 'healthy' }

  // Lifecycle status is authoritative
  if (lifecycleStatus === AgentLifecycleStatus.FAILED) {
    return {
      status: 'failed',
      message:
        'The sandbox environment failed to start. You can try re-provisioning.',
    }
  }
  if (lifecycleStatus === AgentLifecycleStatus.TERMINATED) {
    return {
      status: 'terminated',
      message:
        "This agent's sandbox has been terminated. Re-provision to continue.",
    }
  }
  if (lifecycleStatus === AgentLifecycleStatus.SLEEPING) {
    return {
      status: 'sleeping',
      message: 'Sleeping. Will wake automatically when you send a message.',
    }
  }
  if (lifecycleStatus === AgentLifecycleStatus.WAKING) {
    return { status: 'waking', message: 'Waking up...' }
  }
  if (
    lifecycleStatus === AgentLifecycleStatus.PROVISIONING ||
    lifecycleStatus === AgentLifecycleStatus.CREATED
  ) {
    // Paused compute never leaves CREATED: nothing is being provisioned, so
    // don't promise a sandbox that will never arrive.
    if (!sandboxId && billingPaused) return SANDBOX_PAUSED
    if (sandboxInstance?.status?.toLowerCase() === 'pending') {
      return {
        status: 'loading',
        message: 'Sandbox is still starting in the cluster.',
      }
    }
    return { status: 'loading', message: 'Preparing sandbox environment...' }
  }

  // For idle/running agents, verify the sandbox actually exists
  if (!sandboxId) {
    if (billingPaused) return SANDBOX_PAUSED
    // No sandbox_id: the server is likely auto-reprovisioning after a restart
    return {
      status: 'reconnecting',
      message: 'Setting up sandbox environment...',
    }
  }

  if (isLoading) return { status: 'loading' }

  // Sandbox is gone (404 or error): the server auto-reprovisions, show reconnecting
  if (sandboxError) {
    return { status: 'reconnecting', message: 'Reconnecting to sandbox...' }
  }

  if (sandboxInstance) {
    const sbStatus = sandboxInstance.status?.toLowerCase()
    if (sbStatus === 'stopped' || sbStatus === 'exited') {
      return { status: 'reconnecting', message: 'Restarting sandbox...' }
    }
    if (sbStatus === 'failed' || sbStatus === 'error') {
      return {
        status: 'failed',
        message: 'The sandbox is in a failed state. Try re-provisioning.',
      }
    }
  }

  return { status: 'healthy' }
}

// ── Sandbox health indicator ────────────────────────────────────────

/** A quiet one-line notice under the chat row. */
const NOTICE = 'flex items-center gap-2.5 rounded-md border border-[var(--es-edge)] bg-[var(--es-control-bg)] px-3 py-2'

function SandboxHealthIndicator({
  health,
  onRetry,
  isRetrying,
}: {
  health: SandboxHealthState
  onRetry: () => void
  isRetrying: boolean
}) {
  if (health.status === 'healthy') return null

  // Loading, reconnecting, waking: nothing to do but wait.
  if (
    health.status === 'loading' ||
    health.status === 'reconnecting' ||
    health.status === 'waking'
  ) {
    return (
      <div className="mx-4 mt-2">
        <div role="status" className={NOTICE}>
          <Spinner className="text-brand-main-400" />
          <span className="text-xs text-brand-main-300">
            {health.message ?? 'Preparing sandbox environment...'}
          </span>
        </div>
      </div>
    )
  }

  if (health.status === 'sleeping') {
    return (
      <div className="mx-4 mt-2">
        <div className={NOTICE}>
          <Moon className="size-3.5 shrink-0 text-brand-main-400" />
          <span className="text-xs text-brand-main-300">{health.message}</span>
        </div>
      </div>
    )
  }

  // Paused for billing: retrying will not help, send them to billing.
  if (health.status === 'paused') {
    return (
      <div className="mx-4 mt-2">
        <div role="alert" className="flex items-start gap-3 rounded-md border border-warning-border bg-warning-surface px-3 py-2.5">
          <AlertTriangle className="mt-0.5 size-4 shrink-0 text-warning" />
          <div className="min-w-0 flex-1">
            <p className="text-xs font-medium text-brand-main-50">
              Sandbox compute is paused
            </p>
            <p className="mt-1 text-xs text-brand-main-300">{health.message}</p>
          </div>
          <Button
            size="xs"
            variant="outline"
            className="shrink-0 px-2"
            onClick={() => window.open(getCloudBillingUrl(), '_blank')}
          >
            Open billing
          </Button>
        </div>
      </div>
    )
  }

  // Failed or terminated: needs the user to act.
  return (
    <div className="mx-4 mt-2">
      <div role="alert" className="flex items-center gap-3 rounded-md border border-danger-border bg-danger-surface px-3 py-2.5">
        <AlertTriangle className="size-4 shrink-0 text-danger" />
        <span className="min-w-0 flex-1 text-xs text-danger">{health.message}</span>
        <Button
          size="xs"
          variant="outline"
          className="shrink-0 px-2"
          onClick={onRetry}
          disabled={isRetrying}
        >
          <RefreshCw className={`size-3 ${isRetrying ? 'animate-spin' : ''}`} />
          {isRetrying ? 'Checking' : 'Retry'}
        </Button>
      </div>
    </div>
  )
}

// ── Main layout ─────────────────────────────────────────────────────

function AgentDetailLayout() {
  const { agentId } = Route.useParams()
  const { data: agent, isLoading, error } = useAgent(agentId)
  const matchRoute = useMatchRoute()
  const queryClient = useQueryClient()
  const { data: session } = useSession()
  const orgId = session?.user?.organizations?.[0]?.id ?? ''

  // Subscribe to backend-emitted lifecycle transitions so status badges
  // and recovery messages update live (no 30s polling delay) when the
  // reconciler attempts/finishes a recovery, sleeps the sandbox, etc.
  useAgentLifecycleStream(agentId, orgId, { enabled: !!agentId && !!orgId })

  const isPersistent = agent?.lifecycleMode === AgentLifecycleMode.PERSISTENT
  const isProvisioning =
    isPersistent &&
    (agent?.lifecycleStatus === AgentLifecycleStatus.PROVISIONING ||
      agent?.lifecycleStatus === AgentLifecycleStatus.CREATED)

  const sandboxHealth = useSandboxHealth(agent)
  const [isRetrying, setIsRetrying] = useState(false)

  const handleRetry = useCallback(async () => {
    setIsRetrying(true)
    await queryClient.invalidateQueries({ queryKey: ['sandbox-health'] })
    await queryClient.invalidateQueries({ queryKey: ['agents'] })
    setTimeout(() => setIsRetrying(false), 1000)
  }, [queryClient])

  // Poll faster when reconnecting/waking/provisioning/sleeping (sleeping polls
  // so that after auto-wake the UI updates promptly)
  useEffect(() => {
    const shouldPoll =
      isProvisioning ||
      sandboxHealth.status === 'waking' ||
      sandboxHealth.status === 'reconnecting' ||
      sandboxHealth.status === 'sleeping'
    if (!shouldPoll) return
    const interval = setInterval(() => {
      queryClient.invalidateQueries({ queryKey: ['agents'] })
      queryClient.invalidateQueries({ queryKey: ['sandbox-health'] })
    }, 3000)
    return () => clearInterval(interval)
  }, [isProvisioning, sandboxHealth.status, queryClient, agentId])

  if (isLoading) {
    return <SkelRows count={6} label="Loading agent" lines={1} meta flush className="es-rule-b" />
  }

  if (error || !agent) {
    // A missing agent is not a failure to load; say it plainly.
    const notFound = !error || /not.?found/i.test(error.message)
    return (
      <ListEmpty
        icon="lucide:triangle-alert"
        title={notFound ? 'Agent not found' : 'Could not load this agent'}
        action={
          <Link to="/deployments/agents" className="text-sm text-brand-main-100 underline decoration-dashed decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50">
            Back to agents
          </Link>
        }
      >
        {notFound ? 'It may have been deleted, or you may not have access to it.' : error?.message}
      </ListEmpty>
    )
  }

  const isOnChatTab = !!matchRoute({
    to: '/deployments/agents/$agentId/chat',
    params: { agentId },
  })
  // While provisioning, the full-height panel below carries the message
  // (including the paused one), so don't render it twice.
  const showHealthIndicator =
    isOnChatTab &&
    isPersistent &&
    !isProvisioning &&
    sandboxHealth.status !== 'healthy' &&
    sandboxHealth.status !== 'loading'

  // The agent's pages are the shell's frame tabs; the chat tab keeps its
  // session controls in a slim row under them.
  return (
    <div className="flex flex-col h-full w-full">
      <AgentPageActions agent={agent} showDownload={isOnChatTab} />
      {isOnChatTab && !isProvisioning && (
        <div className="flex shrink-0 items-center justify-end px-4 py-1.5">
          <ChatStatusBar
            agentId={agentId}
            primarySessionId={agent.primarySessionId}
          />
        </div>
      )}

      {showHealthIndicator && (
        <SandboxHealthIndicator
          health={sandboxHealth}
          onRetry={handleRetry}
          isRetrying={isRetrying}
        />
      )}

      <div className="flex-1 min-h-0 overflow-hidden">
        {isProvisioning && isOnChatTab ? (
          sandboxHealth.status === 'paused' ? (
            <div role="alert" className="flex h-full flex-col items-center justify-center gap-4 px-6 text-center">
              <AlertTriangle className="size-6 text-warning" />
              <div className="flex flex-col gap-1.5">
                <span className="text-sm font-medium text-brand-main-50">
                  Sandbox compute is paused
                </span>
                <p className="max-w-sm text-xs text-brand-main-400">
                  {sandboxHealth.message} This agent stays in Created until
                  compute resumes.
                </p>
              </div>
              <Button
                size="sm"
                variant="outline"
                onClick={() => window.open(getCloudBillingUrl(), '_blank')}
              >
                Open billing
              </Button>
            </div>
          ) : (
            <div role="status" className="flex h-full flex-col items-center justify-center gap-4 px-6 text-center">
              <div className="flex items-center gap-2.5">
                <Spinner className="size-4 text-brand-main-300" />
                <span className="text-sm font-medium text-brand-main-50">
                  Provisioning agent...
                </span>
              </div>
              <p className="max-w-sm text-xs text-brand-main-400">
                Setting up the sandbox environment. This may take a moment. Chat
                will be available once provisioning completes.
              </p>
            </div>
          )
        ) : (
          <Outlet />
        )}
      </div>
    </div>
  )
}

/**
 * Edit and Download JSON at the right of the agent's tabs. Edit keeps the
 * resource:edit gate it had in the top bar; Download JSON is for the chat tab.
 */
function AgentPageActions({
  agent,
  showDownload,
}: {
  agent: AgentDefinition
  showDownload: boolean
}) {
  const canEdit = usePermissions().can('resource:edit')
  const [editOpen, setEditOpen] = useState(false)
  if (!canEdit && !showDownload) return null
  return (
    <PageTabsTrailing>
      {showDownload && (
        <Button
          variant="outline"
          size="sm"
          className="h-7"
          title="Download session JSON"
          onClick={() => requestAgentSessionJsonDownload()}
        >
          <Download />
          Download JSON
        </Button>
      )}
      {canEdit && (
        <>
          <Button
            variant="outline"
            size="sm"
            className="h-7"
            onClick={() => setEditOpen(true)}
          >
            Edit
          </Button>
          <AgentFormDialog open={editOpen} onOpenChange={setEditOpen} agent={agent} />
        </>
      )}
    </PageTabsTrailing>
  )
}

function ChatStatusBar({
  agentId,
  primarySessionId,
}: {
  agentId: string
  primarySessionId?: string
}) {
  const { sessionId, switchSession, resetSessionPointer, isStreaming } =
    useAgentChatSession(agentId, primarySessionId)

  const { data: session } = useSession_(sessionId ?? '')
  const completeMutation = useCompleteSession()

  const storeEntry = useAgentSessionStore((s) =>
    sessionId ? s.sessions[sessionId] : undefined,
  )
  const storeStreaming = storeEntry?.isStreaming ?? false

  // Side panel state
  const hasWorkflowPanel = useSidePanelStore((s) =>
    sessionId ? !!s.workflowPanels[sessionId] : false,
  )
  const workflowPanelVisible = useSidePanelStore((s) => s.workflowPanelVisible)
  const toggleWorkflowPanel = useSidePanelStore((s) => s.toggleWorkflowPanel)

  const streaming = isStreaming || storeStreaming
  const effectiveStatus = streaming ? SessionStatus.RUNNING : session?.status
  const statusWord =
    effectiveStatus != null
      ? (STATUS_WORD[effectiveStatus] ?? { label: 'Unknown', tone: 'idle' as const })
      : null

  const isActive = session ? session.status !== SessionStatus.CANCELLED : false
  const isDormant = session
    ? session.status === SessionStatus.COMPLETED ||
      session.status === SessionStatus.FAILED
    : false
  const showClose = isActive && !streaming && !isDormant

  return (
    <div className="flex items-center gap-1">
      {sessionId && statusWord && (
        <StateWord
          tone={statusWord.tone}
          busy={statusWord.busy}
          className="px-2 text-xs"
        >
          {streaming ? 'Streaming' : statusWord.label}
        </StateWord>
      )}
      {sessionId && showClose && (
        <button
          type="button"
          onClick={() => completeMutation.mutate(sessionId)}
          disabled={completeMutation.isPending}
          className={QUIET_BUTTON}
        >
          {completeMutation.isPending ? 'Closing...' : 'Close'}
        </button>
      )}
      {sessionId && (
        <>
          <button
            type="button"
            onClick={() =>
              window.dispatchEvent(
                new Event(`session-timeline:open-activity:${sessionId}`),
              )
            }
            className={QUIET_BUTTON}
          >
            <Terminal />
            Activity
          </button>
          <button
            type="button"
            onClick={() =>
              window.dispatchEvent(
                new Event(`session-timeline:open-sandbox:${sessionId}`),
              )
            }
            className={QUIET_BUTTON}
          >
            <Box />
            Sandbox
          </button>
        </>
      )}
      {hasWorkflowPanel && (
        <QuietIconButton
          label="Toggle Studio preview"
          icon={<Workflow className="size-3.5" />}
          pressed={workflowPanelVisible}
          onClick={toggleWorkflowPanel}
        />
      )}
      {(sessionId || hasWorkflowPanel) && <ToolbarDivider />}
      <ChatSessionSwitcher
        agentId={agentId}
        currentSessionId={sessionId}
        onSwitch={switchSession}
        onNewSession={resetSessionPointer}
      />
    </div>
  )
}
