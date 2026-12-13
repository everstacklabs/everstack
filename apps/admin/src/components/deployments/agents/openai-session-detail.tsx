import { TriangleAlert, Activity } from 'lucide-react'
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { SkelLine, SkelRows } from '@everstack/ui/rows'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { DetailHeading } from '@/components/layout/shell/toolbar-controls'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import {
  coalesceOpenAIHistory,
  eventText,
  openAIEventRole,
  openAIRequest,
  OpenAIRequestError,
  type OpenAICapabilities,
  type OpenAIEvent,
  type OpenAISession,
} from '@/server/openai-agents'
import { OpenAISessionResources } from './openai-session-resources'
import { useOpenAIAgentsScope } from './openai-start-session-dialog'
import { AgentMarkdown } from './agent-markdown'
import {
  ChatAssistantMessage,
  ChatComposer,
  ChatTranscript,
  ChatUserMessage,
} from './chat-presentation'
import {
  openAIInputDisabled,
  openAITurnActive,
} from './openai-session-controls'

const {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  Button,
} = ui
const errorText = (error: unknown) =>
  error instanceof Error
    ? error.message
    : 'Request failed. Refresh to recover the current state.'

export function OpenAISessionDetail({
  sessionId,
  onDeleted,
}: {
  sessionId: string
  onDeleted?: () => void
}) {
  const { authenticated, scope } = useOpenAIAgentsScope()
  const cache = useQueryClient()
  const [followup, setFollowup] = useState('')
  const [deleteOpen, setDeleteOpen] = useState(false)
  const [intent, setIntent] = useState<{
    idempotency_key: string
    input: string
  } | null>(null)
  const scrollRef = useRef<HTMLDivElement>(null)
  const followingRef = useRef(true)
  const key = ['openai-agents', scope]
  const capabilities = useQuery({
    queryKey: [...key, 'capabilities'],
    queryFn: () => openAIRequest<OpenAICapabilities>('/capabilities'),
    enabled: authenticated,
    retry: false,
  })
  const detail = useQuery({
    queryKey: [...key, 'session', sessionId],
    queryFn: () =>
      openAIRequest<OpenAISession>(
        `/sessions/${encodeURIComponent(sessionId)}`,
      ),
    enabled: authenticated && !!sessionId,
    refetchInterval: 3000,
    retry: false,
  })
  const events = useQuery({
    queryKey: [...key, 'events', sessionId],
    queryFn: async () => {
      const all: OpenAIEvent[] = []
      let cursor = 0
      for (let page = 0; page < 100; page++) {
        const result = await openAIRequest<{
          data: OpenAIEvent[]
          next_cursor: number
          has_more: boolean
        }>(
          `/sessions/${encodeURIComponent(sessionId)}/events?after=${cursor}&limit=100`,
        )
        all.push(...result.data)
        if (!result.has_more) return all
        if (result.next_cursor <= cursor)
          throw new Error('History cursor did not advance. Refresh to recover.')
        cursor = result.next_cursor
      }
      throw new Error(
        'This session has more history than this view can load. Export it through the SDK.',
      )
    },
    enabled: authenticated && !!sessionId,
    refetchInterval: 3000,
    retry: false,
  })
  const control = useMutation({
    mutationFn: ({
      action,
      body,
    }: {
      action: 'input' | 'cancel' | 'delete'
      body?: unknown
    }) =>
      openAIRequest<OpenAISession>(
        `/sessions/${encodeURIComponent(sessionId)}${action === 'delete' ? '' : `/${action}`}`,
        action === 'delete' ? 'DELETE' : 'POST',
        body,
      ),
    retry: false,
    onError: (error) => {
      if (
        error instanceof OpenAIRequestError &&
        [400, 403, 404].includes(error.status)
      )
        setIntent(null)
    },
    onSuccess: (_, variables) => {
      if (variables.action === 'input') {
        setFollowup('')
        setIntent(null)
      }
      if (variables.action === 'delete') onDeleted?.()
      void cache.invalidateQueries({ queryKey: key })
    },
  })
  const current = detail.data
  const history = useMemo(
    () =>
      coalesceOpenAIHistory(events.data ?? []).filter(
        (event) => eventText(event) || event.tool_failed,
      ),
    [events.data],
  )
  useEffect(() => {
    const node = scrollRef.current
    if (node && followingRef.current) node.scrollTop = node.scrollHeight
  }, [history])
  if (detail.isPending && !current)
    return (
      <div className="flex h-full min-h-0 flex-col">
        <SessionToolbar />
        <div className="min-h-0 flex-1 overflow-hidden">
          <div className="mx-auto max-w-3xl space-y-6 py-6 pl-6 pr-3">
            <SkelRows count={3} label="Loading session" lead="none" lines={2} bare />
            <SkelLine className="ml-auto h-8 w-2/5 rounded-md" />
          </div>
        </div>
      </div>
    )
  if (!current)
    return (
      <div className="flex h-full min-h-0 flex-col">
        <SessionToolbar />
        <Failure
          error={detail.error ?? new Error('Session not found')}
          onRetry={() => detail.refetch()}
          full
        />
      </div>
    )
  const environmentTerminal =
    !!current.environment_cleanup_status &&
    current.environment_cleanup_status !== 'active'
  const turnActive = openAITurnActive(current.status)
  const controlsAvailable =
    !capabilities.isPending &&
    !capabilities.error &&
    capabilities.data?.can_run_sessions === true
  const effectiveCapabilities = capabilities.data
    ? {
        ...capabilities.data,
        can_run_sessions: controlsAvailable,
        can_resolve_approvals:
          !capabilities.isPending &&
          !capabilities.error &&
          capabilities.data.can_resolve_approvals,
      }
    : undefined
  const inputDisabled = openAIInputDisabled({
    environmentTerminal,
    ambiguousIntent: !!intent,
    capabilitiesReady: controlsAvailable,
    pending: control.isPending,
  })
  const submit = () => {
    if (inputDisabled || !followup.trim()) return
    const body = { idempotency_key: crypto.randomUUID(), input: followup }
    setIntent(body)
    control.mutate({ action: 'input', body })
  }
  return (
    <div className="flex h-full min-h-0 flex-col">
      <SessionToolbar
        title={current.model}
        meta={`${current.status} · ${
          current.environment.type === 'self_hosted'
            ? 'Everstack sandbox'
            : 'No sandbox'
        } · ${current.readiness}`}
      >
        <Button
          size="sm"
          variant="outline"
          className="h-7"
          disabled={control.isPending || !controlsAvailable || !turnActive}
          onClick={() => control.mutate({ action: 'cancel' })}
        >
          Cancel turn
        </Button>
        <Button
          size="sm"
          variant="outline"
          className="h-7"
          disabled={control.isPending || !controlsAvailable}
          onClick={() => setDeleteOpen(true)}
        >
          Delete
        </Button>
      </SessionToolbar>
      <div
        ref={scrollRef}
        onScroll={(event) => {
          const node = event.currentTarget
          followingRef.current =
            node.scrollHeight - node.scrollTop - node.clientHeight < 60
        }}
        className="min-h-0 flex-1 overflow-y-auto"
      >
        <ChatTranscript>
          {detail.error && (
            <Failure error={detail.error} onRetry={() => detail.refetch()} />
          )}
          {current.last_error && (
            <p
              role="alert"
              className="rounded-md border border-danger-border bg-danger-surface p-3 text-sm text-danger"
            >
              {current.last_error}
            </p>
          )}
          {events.error && (
            <Failure error={events.error} onRetry={() => events.refetch()} />
          )}
          {capabilities.isPending && (
            <p role="status" className="text-xs text-brand-main-400">
              Checking available session controls…
            </p>
          )}
          {capabilities.error && (
            <div
              role="alert"
              className="flex items-center justify-between gap-3 rounded-md border border-warning-border bg-warning-surface p-3 text-xs text-warning"
            >
              <span>
                Session controls are unavailable because runtime capabilities
                could not be loaded.
              </span>
              <Button
                size="sm"
                variant="ghost"
                onClick={() => capabilities.refetch()}
              >
                Refresh
              </Button>
            </div>
          )}
          <div
            className="min-h-64 space-y-6"
            aria-label="Saved session history"
          >
            {history.map((event) => {
              const text = eventText(event)
              const failed = event.tool_failed || /failed/.test(event.type)
              const role = openAIEventRole(event)
              const content = (
                <div
                  className={failed ? 'text-danger' : ''}
                >
                  {text &&
                    (role === 'user' ? (
                      <p className="whitespace-pre-wrap text-sm">{text}</p>
                    ) : (
                      <AgentMarkdown variant="chat">{text}</AgentMarkdown>
                    ))}
                  {event.tool_failed && (
                    <p className="text-xs">
                      Tool failed
                      {eventFailure(event) ? `: ${eventFailure(event)}` : ''}
                    </p>
                  )}
                </div>
              )
              return role === 'user' ? (
                <ChatUserMessage key={event.cursor}>{content}</ChatUserMessage>
              ) : (
                <ChatAssistantMessage key={event.cursor}>
                  <div className="py-3 text-sm text-brand-main-100">
                    {content}
                  </div>
                </ChatAssistantMessage>
              )
            })}
            {!events.isPending && events.data?.length === 0 && (
              <ListEmpty compact icon={Activity} title="No events">
                Saved events appear here as the session runs.
              </ListEmpty>
            )}
          </div>
          {control.error && (
            <div
              role="alert"
              className="flex items-center gap-3 text-sm text-danger"
            >
              <span>{errorText(control.error)}</span>
              {intent && (
                <Button
                  size="sm"
                  variant="outline"
                  disabled={
                    control.isPending ||
                    !controlsAvailable ||
                    environmentTerminal
                  }
                  onClick={() =>
                    control.mutate({ action: 'input', body: intent })
                  }
                >
                  Recover input
                </Button>
              )}
            </div>
          )}
          {effectiveCapabilities && (
            <OpenAISessionResources
              sessionId={current.id}
              scope={scope}
              sandbox={current.environment.type === 'self_hosted'}
              capabilities={effectiveCapabilities}
            />
          )}
          <details className="es-raised rounded-[10px] px-4 py-3 text-xs text-brand-main-300">
            <summary className="cursor-pointer text-[13px] font-medium text-brand-main-200">
              Runtime details
            </summary>
            <dl className="mt-3 grid gap-3 sm:grid-cols-2">
              <div>
                <dt className="text-brand-main-400">Readiness</dt>
                <dd className="mt-0.5 text-brand-main-100">{current.readiness}</dd>
              </div>
              <div>
                <dt className="text-brand-main-400">Cleanup</dt>
                <dd className="mt-0.5 text-brand-main-100">{current.cleanup_status || 'Active'}</dd>
              </div>
              {current.sandbox_id && (
                <div>
                  <dt className="text-brand-main-400">Sandbox</dt>
                  <dd className="mt-0.5 break-all font-mono text-brand-main-100">{current.sandbox_id}</dd>
                </div>
              )}
            </dl>
          </details>
        </ChatTranscript>
      </div>
      <div className="shrink-0 border-t border-[var(--es-edge)]">
        <div className="mx-auto max-w-3xl px-4 py-3">
          <ChatComposer
            id="openai-followup"
            value={followup}
            onChange={setFollowup}
            onSubmit={submit}
            disabled={inputDisabled}
            submitting={control.isPending}
            placeholder={
              environmentTerminal
                ? 'This sandbox is no longer available'
                : control.isPending && control.variables?.action === 'input'
                  ? 'Sending message…'
                  : intent
                    ? 'Input outcome is ambiguous; use Recover input above'
                    : 'Message agent…'
            }
          />
          {environmentTerminal && (
            <p className="mt-2 text-xs text-brand-main-400">
              This session’s sandbox is no longer available. Start a new session
              to continue.
            </p>
          )}
        </div>
      </div>
      <AlertDialog open={deleteOpen} onOpenChange={setDeleteOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete OpenAI session?</AlertDialogTitle>
            <AlertDialogDescription>
              Export any retained files you need first. This removes the saved
              session and releases its environment.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={control.isPending}>
              Cancel
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={control.isPending || !controlsAvailable}
              onClick={(event) => {
                event.preventDefault()
                control.mutate({ action: 'delete' })
                setDeleteOpen(false)
              }}
            >
              Delete session
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

function eventFailure(event: OpenAIEvent): string {
  const value = event.payload.error ?? event.payload.message
  if (typeof value === 'string') return value
  if (
    value &&
    typeof value === 'object' &&
    'message' in value &&
    typeof value.message === 'string'
  )
    return value.message
  return ''
}

/** Which runtime ran the session: informational, so it stays neutral. */
export function RuntimeBadge() {
  return (
    <span className="shrink-0 rounded-sm bg-[var(--es-press)] px-1.5 text-xs leading-5 font-medium text-brand-main-400">
      OpenAI
    </span>
  )
}

/**
 * The page's one row: back to the sessions list, the session's model and
 * state, the runtime, and the session's actions. The title renders for real
 * while the session loads.
 */
function SessionToolbar({
  title,
  meta,
  children,
}: {
  title?: string
  meta?: string
  children?: ReactNode
}) {
  return (
    <PageToolbar>
      <div className="flex min-w-0 flex-1 basis-0 items-center gap-2">
        <DetailHeading
          backTo="/deployments/agents"
          backSearch={{ tab: 'sessions' }}
          backLabel="Sessions"
          title={title ?? 'Session'}
          meta={meta}
        />
        <RuntimeBadge />
      </div>
      {children}
    </PageToolbar>
  )
}

function Failure({
  error,
  onRetry,
  full = false,
}: {
  error: unknown
  onRetry: () => unknown
  /** The session itself could not load: said in the page's place. */
  full?: boolean
}) {
  if (full)
    return (
      <div role="alert">
        <ListEmpty
          icon={TriangleAlert}
          title="Could not load this session"
          action={
            <Button variant="outline" onClick={() => onRetry()}>
              Refresh
            </Button>
          }
        >
          {errorText(error)}
        </ListEmpty>
      </div>
    )
  return (
    <div
      role="alert"
      className="flex items-center justify-between gap-3 rounded-md border border-danger-border bg-danger-surface px-3 py-2 text-sm text-danger"
    >
      <span>{errorText(error)}</span>
      <Button size="sm" variant="outline" className="h-7" onClick={() => onRetry()}>
        Refresh
      </Button>
    </div>
  )
}
