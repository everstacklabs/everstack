import { useEffect, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { useSession } from '@/hooks/auth/use-auth'
import { getApiBaseUrl } from '@/lib/api-url'
import { OpenAIToolPicker } from './openai-tool-picker'
import { OpenAISessionResources } from './openai-session-resources'
import {
  eventText,
  coalesceOpenAIHistory,
  openAIRequest,
  OpenAIRequestError,
  type OpenAICapabilities,
  type OpenAIConnection,
  type OpenAIConnectionInput,
  type OpenAIEvent,
  type OpenAISession,
  type OpenAISessionInput,
  type OpenAIToolSpec,
} from '@/server/openai-agents'

const { Button, Input, Textarea, Label } = ui
const fieldClass = 'flex flex-col gap-1.5'
const errorText = (error: unknown) =>
  error instanceof Error
    ? error.message
    : 'Request failed. Refresh to recover the current state.'
const rejectedBeforeExecution = (error: unknown) =>
  error instanceof OpenAIRequestError && [400, 403, 404].includes(error.status)

export function OpenAIAgentsPanel() {
  const { data: identity } = useSession()
  const userId = identity?.user?.user?.id ?? ''
  const orgId = identity?.user?.organizations?.[0]?.id ?? ''
  const scope = `${getApiBaseUrl()}|${orgId}|${userId}`
  return (
    <ScopedOpenAIAgentsPanel
      key={scope}
      scope={scope}
      authenticated={!!userId}
    />
  )
}

function ScopedOpenAIAgentsPanel({
  scope,
  authenticated,
}: {
  scope: string
  authenticated: boolean
}) {
  const cache = useQueryClient()
  const [selected, setSelected] = useState('')
  const [showConnection, setShowConnection] = useState(false)
  const [editingConnection, setEditingConnection] = useState<
    OpenAIConnection | undefined
  >()
  const [connectionId, setConnectionId] = useState('')
  const [model, setModel] = useState('')
  const [environment, setEnvironment] = useState('none')
  const [input, setInput] = useState('')
  const [followup, setFollowup] = useState('')
  const [tools, setTools] = useState<OpenAIToolSpec[]>([])
  const [createIntent, setCreateIntent] = useState<OpenAISessionInput | null>(
    null,
  )
  const [inputIntent, setInputIntent] = useState<{
    idempotency_key: string
    input: string
  } | null>(null)
  const followupRef = useRef<HTMLTextAreaElement>(null)
  useEffect(() => {
    if (!scope) return
    try {
      setSelected(sessionStorage.getItem('openai-agent-session:' + scope) ?? '')
    } catch {
      /* storage can be disabled */
    }
  }, [scope])
  const selectSession = (id: string) => {
    setSelected(id)
    try {
      sessionStorage.setItem('openai-agent-session:' + scope, id)
    } catch {
      /* optional convenience */
    }
  }
  const key = ['openai-agents', scope]
  const capabilities = useQuery({
    queryKey: [...key, 'capabilities'],
    queryFn: () => openAIRequest<OpenAICapabilities>('/capabilities'),
    enabled: authenticated,
    retry: false,
  })
  const connections = useQuery({
    queryKey: [...key, 'connections'],
    queryFn: () => openAIRequest<{ data: OpenAIConnection[] }>('/connections'),
    enabled: authenticated,
    retry: false,
  })
  const sessions = useQuery({
    queryKey: [...key, 'sessions'],
    queryFn: () => openAIRequest<{ data: OpenAISession[] }>('/sessions'),
    enabled: authenticated,
    refetchInterval: 5000,
    retry: false,
  })
  const detail = useQuery({
    queryKey: [...key, 'session', selected],
    queryFn: () =>
      openAIRequest<OpenAISession>(`/sessions/${encodeURIComponent(selected)}`),
    enabled: authenticated && !!selected,
    refetchInterval: 3000,
    retry: false,
  })
  const events = useQuery({
    queryKey: [...key, 'events', selected],
    queryFn: async () => {
      const all: OpenAIEvent[] = []
      let cursor = 0
      // Each fetch recovers the saved timeline. Never resubmit work on reconnect.
      for (let page = 0; page < 100; page++) {
        const result = await openAIRequest<{
          data: OpenAIEvent[]
          next_cursor: number
          has_more: boolean
        }>(
          `/sessions/${encodeURIComponent(selected)}/events?after=${cursor}&limit=100`,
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
    enabled: authenticated && !!selected,
    refetchInterval: 3000,
    retry: false,
  })
  const refresh = () => cache.invalidateQueries({ queryKey: key })
  const create = useMutation({
    mutationFn: (body: OpenAISessionInput) =>
      openAIRequest<OpenAISession>('/sessions', 'POST', body),
    retry: false,
    onError: (error) => {
      if (rejectedBeforeExecution(error)) setCreateIntent(null)
    },
    onSuccess: (session) => {
      selectSession(session.id)
      setCreateIntent(null)
      setInput('')
      void refresh()
    },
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
        `/sessions/${encodeURIComponent(selected)}${action === 'delete' ? '' : '/' + action}`,
        action === 'delete' ? 'DELETE' : 'POST',
        body,
      ),
    retry: false,
    onError: (error) => {
      if (rejectedBeforeExecution(error)) setInputIntent(null)
    },
    onSuccess: (_, variables) => {
      if (variables.action === 'input') {
        setFollowup('')
        setInputIntent(null)
      }
      if (variables.action === 'delete') selectSession('')
      void refresh()
    },
  })
  const currentConnection = connections.data?.data.find(
    (connection) => connection.id === connectionId,
  )
  const current = detail.data
  const modes = capabilities.data?.environment_modes ?? []
  const busy = create.isPending || control.isPending
  const submit = () => {
    const body = createIntent ?? {
      connection_id: connectionId,
      idempotency_key: crypto.randomUUID(),
      model,
      environment: { type: environment },
      input,
      tools,
    }
    setCreateIntent(body)
    create.mutate(body)
  }
  const send = () => {
    const body = inputIntent ?? {
      idempotency_key: crypto.randomUUID(),
      input: followup,
    }
    setInputIntent(body)
    control.mutate({ action: 'input', body })
  }

  return (
    <div className="h-full overflow-auto p-4 md:p-6">
      <div className="mx-auto max-w-6xl space-y-6">
        <header className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h2 className="text-lg font-medium">OpenAI agents</h2>
            <p className="mt-1 text-sm text-muted-foreground">
              Run an OpenAI-managed agent using this instance's connections and
              compute.
            </p>
          </div>
          <Button
            variant="outline"
            disabled={!capabilities.data?.can_manage_connections}
            onClick={() => {
              setEditingConnection(undefined)
              setShowConnection(!showConnection)
            }}
          >
            Add connection
          </Button>
        </header>
        <p className="text-sm text-muted-foreground">
          OpenAI retains session state in the United States. Self-hosted compute
          does not enable Zero Data Retention.
        </p>
        {showConnection && capabilities.data?.can_manage_connections && (
          <ConnectionForm
            key={editingConnection?.id ?? 'new'}
            existing={editingConnection}
            onSaved={() => {
              setShowConnection(false)
              void refresh()
            }}
          />
        )}
        {connections.error && (
          <Failure error={connections.error} onRetry={refresh} />
        )}
        {capabilities.error && (
          <Failure
            error={capabilities.error}
            onRetry={() => capabilities.refetch()}
          />
        )}
        {capabilities.data && !capabilities.data.enabled && (
          <p role="status">
            OpenAI agents are not configured on this instance.
          </p>
        )}
        <div className="grid gap-6 lg:grid-cols-[300px_minmax(0,1fr)]">
          <aside className="space-y-5">
            <form
              className="space-y-3"
              onSubmit={(event) => {
                event.preventDefault()
                submit()
              }}
            >
              <h3 className="font-medium">New session</h3>
              <label className={fieldClass}>
                <span className="text-sm">Connection</span>
                <select
                  aria-label="Connection"
                  className="h-9 rounded-md border bg-background px-2 text-sm"
                  value={connectionId}
                  disabled={!!createIntent}
                  onChange={(event) => {
                    setConnectionId(event.target.value)
                    setModel('')
                  }}
                >
                  <option value="">Select a connection</option>
                  {connections.data?.data.map((connection) => (
                    <option key={connection.id} value={connection.id}>
                      {connection.name} ({connection.status})
                    </option>
                  ))}
                </select>
              </label>
              {currentConnection && (
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  disabled={!capabilities.data?.can_manage_connections}
                  onClick={() => {
                    setEditingConnection(currentConnection)
                    setShowConnection(true)
                  }}
                >
                  Update connection credentials
                </Button>
              )}
              {currentConnection?.last_error && (
                <p className="text-sm text-red-400 light:text-red-700">
                  {currentConnection.last_error}
                </p>
              )}
              <label className={fieldClass}>
                <span className="text-sm">OpenAI model</span>
                <Input
                  value={model}
                  onChange={(event) => setModel(event.target.value)}
                  disabled={!!createIntent}
                  required
                  placeholder="Model available to this project"
                  list="openai-agent-models"
                />
                <datalist id="openai-agent-models">
                  {currentConnection?.allowed_models?.map((name) => (
                    <option key={name} value={name} />
                  ))}
                </datalist>
              </label>
              <label className={fieldClass}>
                <span className="text-sm">Execution environment</span>
                <select
                  className="h-9 rounded-md border bg-background px-2 text-sm"
                  value={environment}
                  disabled={!!createIntent}
                  onChange={(event) => setEnvironment(event.target.value)}
                >
                  {modes.map((mode) => (
                    <option value={mode} key={mode}>
                      {mode === 'none' ? 'No sandbox' : 'Everstack sandbox'}
                    </option>
                  ))}
                </select>
              </label>
              <label className={fieldClass}>
                <span className="text-sm">Task</span>
                <Textarea
                  value={input}
                  onChange={(event) => setInput(event.target.value)}
                  required
                  disabled={!!createIntent}
                  rows={4}
                />
              </label>
              <OpenAIToolPicker
                supported={capabilities.data?.tool_types ?? []}
                value={tools}
                onChange={setTools}
                disabled={
                  !!createIntent || !capabilities.data?.can_run_sessions
                }
              />
              <Button
                type="submit"
                disabled={
                  busy ||
                  !capabilities.data?.can_run_sessions ||
                  !connectionId ||
                  !model.trim() ||
                  !input.trim() ||
                  !modes.includes(environment) ||
                  !capabilities.data?.enabled
                }
              >
                {create.isPending
                  ? 'Creating…'
                  : createIntent
                    ? 'Recover creation'
                    : 'Start session'}
              </Button>
              {create.error && (
                <p
                  role="alert"
                  className="text-sm text-red-400 light:text-red-700"
                >
                  {errorText(create.error)}{' '}
                  {createIntent
                    ? 'Your original request is retained for recovery. Check the session list before starting another task.'
                    : 'Update the request or your connection before trying again.'}
                </p>
              )}
            </form>
            <section className="space-y-2">
              <h3 className="font-medium">Sessions</h3>
              {sessions.isPending && (
                <p role="status" className="text-sm">
                  Loading sessions…
                </p>
              )}
              {sessions.error && (
                <Failure
                  error={sessions.error}
                  onRetry={() => sessions.refetch()}
                />
              )}
              {sessions.data?.data.length === 0 && (
                <p className="text-sm text-muted-foreground">
                  Your sessions will appear here.
                </p>
              )}
              {sessions.data?.data.map((session) => (
                <button
                  key={session.id}
                  type="button"
                  disabled={busy}
                  onClick={() => {
                    selectSession(session.id)
                    setInputIntent(null)
                    control.reset()
                  }}
                  className={`block w-full rounded-md px-3 py-2 text-left text-sm hover:bg-muted ${selected === session.id ? 'bg-muted' : ''}`}
                  aria-pressed={selected === session.id}
                >
                  <span className="block truncate">{session.model}</span>
                  <span className="text-xs text-muted-foreground">
                    {session.status} · {session.id.slice(0, 8)}
                  </span>
                </button>
              ))}
            </section>
          </aside>
          <section className="min-w-0 space-y-4" aria-label="Session detail">
            {!selected && (
              <div className="py-16 text-center text-sm text-muted-foreground">
                Start a task or open a saved session.
              </div>
            )}
            {detail.error && (
              <Failure error={detail.error} onRetry={() => detail.refetch()} />
            )}
            {selected && current && (
              <>
                <div className="flex flex-wrap justify-between gap-3">
                  <div>
                    <h3 className="font-medium">{current.model}</h3>
                    <p className="text-sm text-muted-foreground">
                      Session: {current.status} · Environment:{' '}
                      {current.readiness}
                    </p>
                  </div>
                  <div className="flex gap-2">
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy || !capabilities.data?.can_run_sessions}
                      onClick={() => control.mutate({ action: 'cancel' })}
                    >
                      Cancel turn
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy || !capabilities.data?.can_run_sessions}
                      onClick={() => {
                        if (
                          window.confirm(
                            'Delete this session? Export any files you need first.',
                          )
                        )
                          control.mutate({ action: 'delete' })
                      }}
                    >
                      Delete
                    </Button>
                  </div>
                </div>
                {current.last_error && (
                  <p
                    role="alert"
                    className="text-sm text-red-400 light:text-red-700"
                  >
                    {current.last_error}
                  </p>
                )}
                {current.cleanup_status &&
                  !['none', 'active'].includes(current.cleanup_status) && (
                    <p className="text-sm">Cleanup: {current.cleanup_status}</p>
                  )}
                {events.error && (
                  <Failure
                    error={events.error}
                    onRetry={() => events.refetch()}
                  />
                )}
                <div
                  className="min-h-48 max-h-[50vh] overflow-auto space-y-3"
                  aria-label="Saved session history"
                >
                  {coalesceOpenAIHistory(events.data ?? []).map((event) => {
                    const text = eventText(event)
                    return (
                      <div
                        key={event.cursor}
                        className={
                          event.tool_failed || /failed/.test(event.type)
                            ? 'text-red-400 light:text-red-700'
                            : ''
                        }
                      >
                        {text ? (
                          <p className="whitespace-pre-wrap break-words text-sm">
                            {text}
                          </p>
                        ) : (
                          <p className="text-xs text-muted-foreground">
                            {event.type
                              .replace('agent.session.', '')
                              .replaceAll('.', ' ')}
                          </p>
                        )}
                        {event.tool_failed && (
                          <p className="text-xs">
                            This tool failed. A completed turn does not erase
                            that failure.
                          </p>
                        )}
                      </div>
                    )
                  })}
                </div>
                <form
                  className="space-y-2"
                  onSubmit={(event) => {
                    event.preventDefault()
                    send()
                  }}
                >
                  <Label htmlFor="openai-followup">Continue this session</Label>
                  <Textarea
                    ref={followupRef}
                    id="openai-followup"
                    value={followup}
                    onChange={(event) => setFollowup(event.target.value)}
                    disabled={!!inputIntent}
                    required
                    rows={3}
                  />
                  <Button
                    type="submit"
                    disabled={
                      busy ||
                      !followup.trim() ||
                      !capabilities.data?.can_run_sessions
                    }
                  >
                    {control.isPending
                      ? 'Sending…'
                      : inputIntent
                        ? 'Recover input'
                        : 'Send follow-up'}
                  </Button>
                </form>
                {control.error && (
                  <p
                    role="alert"
                    className="text-sm text-red-400 light:text-red-700"
                  >
                    {errorText(control.error)}
                  </p>
                )}
                {capabilities.data && (
                  <OpenAISessionResources
                    key={current.id}
                    sessionId={current.id}
                    scope={scope}
                    sandbox={current.environment.type === 'self_hosted'}
                    capabilities={capabilities.data}
                  />
                )}
              </>
            )}
          </section>
        </div>
      </div>
    </div>
  )
}

function Failure({
  error,
  onRetry,
}: {
  error: unknown
  onRetry: () => unknown
}) {
  return (
    <div role="alert" className="flex items-center gap-3 text-sm">
      <span className="text-red-400 light:text-red-700">
        {errorText(error)}
      </span>
      <Button variant="ghost" size="sm" onClick={() => onRetry()}>
        Refresh
      </Button>
    </div>
  )
}

function ConnectionForm({
  existing,
  onSaved,
}: {
  existing?: OpenAIConnection
  onSaved: () => void
}) {
  const [values, setValues] = useState<OpenAIConnectionInput>({
    name: existing?.name ?? '',
    api_key: '',
  })
  const save = useMutation({
    mutationFn: () =>
      openAIRequest<OpenAIConnection>(
        existing
          ? '/connections/' + encodeURIComponent(existing.id)
          : '/connections',
        existing ? 'PATCH' : 'POST',
        Object.fromEntries(
          Object.entries(values).filter(([, value]) => value !== ''),
        ),
      ),
    retry: false,
    onSuccess: () => {
      setValues({ name: '', api_key: '' })
      onSaved()
    },
  })
  return (
    <form
      className="max-w-xl space-y-3 rounded-md bg-muted/30 p-4"
      onSubmit={(event) => {
        event.preventDefault()
        save.mutate()
      }}
    >
      <h3 className="font-medium">Connect an OpenAI project</h3>
      <p className="text-sm text-muted-foreground">
        The application key stays on the server. For Everstack compute, add a
        separate environment-only executor key owned by the same project and
        principal.
      </p>
      <p className="text-sm text-muted-foreground">
        Create the second key in{' '}
        <a
          className="underline underline-offset-4"
          href="https://platform.openai.com/agents?tab=environments&environment_view=keys"
          target="_blank"
          rel="noreferrer"
        >
          OpenAI Environment keys
        </a>
        . Select the same project and account as the application key, and set
        every other permission to None.
      </p>
      {(
        [
          ['name', 'Connection name', false],
          ['api_key', 'Application API key', true],
          ['executor_key', 'Restricted executor key', true],
          ['project_id', 'OpenAI project ID', false],
          ['organization_id', 'OpenAI organization ID', false],
          ['principal_id', 'OpenAI service account or user ID', false],
        ] as const
      ).map(([name, label, secret]) => (
        <label key={name} className={fieldClass}>
          <span className="text-sm">{label}</span>
          <Input
            type={secret ? 'password' : 'text'}
            autoComplete={secret ? 'new-password' : 'off'}
            value={values[name] ?? ''}
            required={name === 'name' || (!existing && name === 'api_key')}
            onChange={(event) =>
              setValues({ ...values, [name]: event.target.value })
            }
          />
        </label>
      ))}
      <Button disabled={save.isPending} type="submit">
        {save.isPending ? 'Saving…' : 'Save connection'}
      </Button>
      {save.error && (
        <p role="alert" className="text-sm text-red-400 light:text-red-700">
          {errorText(save.error)}
        </p>
      )}
    </form>
  )
}
