import { forwardRef, useImperativeHandle, useState } from 'react'
import { useSession } from '@/hooks/auth'
import { replayMask } from '@/lib/replay-privacy'
import { Link2, Check, Network } from 'lucide-react'
import { ui } from '@everstack/ui'
import { SkelRows } from '@everstack/ui/rows'
import {
  describeInteropError,
  useDeleteRemoteAgent,
  useRemoteAgents,
  useUpsertRemoteAgent,
  type RemoteAgent,
} from '@/hooks/gateway/use-interop'
import { ExternalRuns, pendingRunRemote } from './external-runs'
import { ListEmpty } from '@/components/layout/shell/list-empty'

const {
  Button,
  Checkbox,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} = ui

// Keep URL credentials, queries and fragments out of workspace lists.
function displayEndpoint(endpoint: string) {
  try {
    const url = new URL(endpoint)
    return url.host + url.pathname
  } catch {
    return 'Endpoint unavailable'
  }
}

type Protocol = RemoteAgent['protocol']

// Legacy first and the default: Everstack's own A2A server and most deployed
// agents speak it.
const PROTOCOLS: { value: Protocol; label: string }[] = [
  { value: 'a2a-legacy', label: 'Legacy A2A 0.2 / 0.3 · JSON-RPC' },
  { value: 'a2a-1.0', label: 'A2A 1.0 · JSON-RPC' },
]

const inputClass = 'bg-[var(--es-control-bg)] border-[var(--es-edge)] text-brand-main-50'
const selectTriggerClass = 'w-full bg-[var(--es-control-bg)] border-[var(--es-edge)] text-brand-main-50'
const selectContentClass = 'bg-brand-main-900 border-[var(--es-edge)] text-brand-main-50'

/** Lets a page toolbar open the Add form. */
export type RemoteAgentsHandle = { add: () => void }

export const RemoteAgents = forwardRef<
  RemoteAgentsHandle,
  {
    /** Draws Add remote agent in the section head; off when the page toolbar has it. */
    inlineAdd?: boolean
  }
>(function RemoteAgents(props, ref) {
  const { data: session } = useSession()
  const scope = JSON.stringify([session?.user?.user?.id, session?.user?.organizations?.[0]?.id])
  return <Connections key={scope} scope={scope} inlineAdd={props.inlineAdd ?? true} ref={ref} />
})

const Connections = forwardRef<RemoteAgentsHandle, { scope: string; inlineAdd: boolean }>(
  function Connections({ scope, inlineAdd }, ref) {
    const remotes = useRemoteAgents()
    const [removing, setRemoving] = useState<RemoteAgent | null>(null)
    const upsert = useUpsertRemoteAgent()
    const del = useDeleteRemoteAgent()
    const [open, setOpen] = useState(false)
    const [editing, setEditing] = useState<RemoteAgent | null>(null)
    const [name, setName] = useState('')
    const [endpoint, setEndpoint] = useState('')
    const [protocol, setProtocol] = useState<Protocol>('a2a-legacy')
    const [routingTenant, setRoutingTenant] = useState('')
    const [token, setToken] = useState('')
    const [clearToken, setClearToken] = useState(false)
    // Starts on the connection of the last submission so returning to this tab
    // after a failed send can retry it unchanged.
    const [selected, setSelected] = useState(() => pendingRunRemote(scope))

    const edit = (remote: RemoteAgent | null) => {
      setEditing(remote)
      setName(remote?.name ?? '')
      setEndpoint(remote?.endpoint ?? '')
      setProtocol(remote?.protocol ?? 'a2a-legacy')
      setRoutingTenant(remote?.routing_tenant ?? '')
      setToken('')
      setClearToken(false)
      upsert.reset()
      setOpen(true)
    }
    const changeProtocol = (value: Protocol) => {
      setProtocol(value)
      // A routing tenant is an A2A 1.0 field; legacy connections reject one.
      if (value === 'a2a-legacy') setRoutingTenant('')
    }
    const routing = protocol === 'a2a-1.0' ? routingTenant.trim() : ''
    const connectionChanged =
      editing !== null &&
      (endpoint.trim() !== editing.endpoint ||
        protocol !== editing.protocol ||
        routing !== (editing.routing_tenant ?? ''))
    const credentialChangeNeeded =
      Boolean(editing?.has_credential) && connectionChanged && !token && !clearToken
    const save = () => {
      if (!name.trim() || !endpoint.trim() || credentialChangeNeeded || upsert.isPending) return
      upsert.mutate(
        {
          name: name.trim(),
          endpoint: endpoint.trim(),
          protocol,
          routing_tenant: routing,
          auth_token: clearToken ? '' : token || undefined,
        },
        {
          onSuccess: () => {
            setOpen(false)
            setToken('')
            setSelected(name.trim())
          },
        },
      )
    }
    const list = remotes.data ?? []
    useImperativeHandle(ref, () => ({ add: () => edit(null) }))

    return (
      <div {...replayMask}>
        <div
          className={
            'grid min-w-0 items-start border-b border-[var(--es-edge)] ' +
            (list.length ? 'lg:grid-cols-[minmax(280px,2fr)_3fr]' : '')
          }
        >
          <section className={list.length ? 'min-w-0 lg:border-r lg:border-[var(--es-edge)]' : 'min-w-0'}>
            {list.length > 0 && (
              <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-4">
                <h2 className="text-sm font-medium text-brand-main-50">Saved connections</h2>
                {inlineAdd && list.length > 0 && (
                  <Button variant="outline" size="sm" onClick={() => edit(null)}>
                    Add remote agent
                  </Button>
                )}
                <p className="w-full text-xs leading-5 text-brand-main-300">
                  Shared in this workspace. Choose a connection to send a task.
                </p>
              </div>
            )}
            {remotes.isLoading && <SkelRows count={3} label="Loading connections" lines={2} trail="button" />}
            {remotes.isError && (
              <p role="alert" className="px-4 pb-4 text-sm text-danger">
                Unable to load connections.{' '}
                <button className="underline" onClick={() => void remotes.refetch()}>
                  Retry
                </button>
              </p>
            )}
            <div className="max-h-96 overflow-auto">
              {list.map((remote) => {
                const isSelected = remote.name === selected
                return (
                  <div
                    key={remote.id}
                    className={
                      'flex flex-wrap items-center gap-2 border-t border-[var(--es-edge)] px-4 py-3 ' +
                      (isSelected ? 'bg-[var(--es-press)] font-medium text-brand-main-50 shadow-[var(--es-selected-shadow)]' : '')
                    }
                  >
                    <button
                      type="button"
                      onClick={() => setSelected(remote.name)}
                      aria-pressed={isSelected}
                      aria-labelledby={'remote-use-' + remote.id}
                      className="flex min-w-0 w-full items-center gap-3 text-left"
                    >
                      <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-[var(--es-press)] text-brand-main-200">
                        {isSelected ? <Check className="size-4" /> : <Link2 className="size-4" />}
                      </span>
                      <span className="min-w-0 flex-1">
                        <span
                          id={'remote-use-' + remote.id}
                          className="block truncate text-sm font-medium text-brand-main-50"
                        >
                          <span className="sr-only">Use </span>
                          {remote.name}
                        </span>
                        <span className="block truncate text-xs text-brand-main-300">
                          {remote.protocol === 'a2a-1.0' ? 'A2A 1.0' : 'Legacy A2A'} ·{' '}
                          {remote.has_credential ? 'Credential saved' : 'No credential'}
                        </span>
                      </span>
                    </button>
                    <span className="min-w-0 flex-1 truncate pl-10 text-xs text-brand-main-400">
                      {displayEndpoint(remote.endpoint)}
                    </span>
                    <button
                      className="px-1 py-1 text-xs text-brand-main-200 hover:underline"
                      onClick={() => edit(remote)}
                    >
                      Edit
                    </button>
                    <button
                      className="px-1 py-1 text-xs text-brand-main-300 hover:text-danger"
                      onClick={() => {
                        del.reset()
                        setRemoving(remote)
                      }}
                    >
                      Remove
                    </button>
                  </div>
                )
              })}
            </div>
            {remotes.isSuccess && !list.length && (
              <ListEmpty
                icon={Network}
                title="No remote agents yet"
                action={inlineAdd ? <Button onClick={() => edit(null)}>Add remote agent</Button> : undefined}
              >
                Add a service endpoint to send tasks to an external agent. Saved connections are shared in
                this workspace.
              </ListEmpty>
            )}
          </section>
          <ExternalRuns scope={scope} remotes={list} selected={selected} onSelect={setSelected} />
        </div>
        <Dialog
          open={!!removing}
          onOpenChange={(v) => {
            if (!v && !del.isPending) setRemoving(null)
          }}
        >
          {removing && (
            <DialogContent {...replayMask}>
              <DialogTitle>Remove connection?</DialogTitle>
              <DialogDescription>
                People in this workspace will no longer be able to send tasks to {removing.name} through this
                connection.
              </DialogDescription>
              {del.isError && (
                <p role="alert" className="text-sm text-danger">
                  Could not remove this connection. Try again.
                </p>
              )}
              <div className="flex justify-end gap-2">
                <Button variant="outline" disabled={del.isPending} onClick={() => setRemoving(null)}>
                  Cancel
                </Button>
                <Button
                  variant="destructive"
                  disabled={del.isPending}
                  onClick={() =>
                    del.mutate(
                      { id: removing.id },
                      {
                        onSuccess: () => {
                          if (selected === removing.name) setSelected('')
                          setRemoving(null)
                        },
                      },
                    )
                  }
                >
                  Remove connection
                </Button>
              </div>
            </DialogContent>
          )}
        </Dialog>
        <Dialog
          open={open}
          onOpenChange={(value) => {
            setOpen(value)
            if (!value) setToken('')
          }}
        >
          <DialogContent {...replayMask} className="max-h-[90dvh] w-full max-w-[560px] overflow-auto">
            <DialogTitle>{editing ? 'Edit remote agent' : 'Add remote agent'}</DialogTitle>
            <DialogDescription className="text-brand-main-300">
              Use the service endpoint and protocol provided by the agent operator.
            </DialogDescription>
            <form
              className="mt-4 space-y-4"
              onSubmit={(event) => {
                event.preventDefault()
                save()
              }}
            >
              <div className="space-y-2">
                <Label htmlFor="ra-name">Name</Label>
                <Input
                  id="ra-name"
                  value={name}
                  disabled={Boolean(editing)}
                  onChange={(event) => setName(event.target.value)}
                  placeholder="research-bot"
                  maxLength={128}
                  required
                  className={inputClass}
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor="ra-endpoint">Endpoint URL</Label>
                <Input
                  id="ra-endpoint"
                  type="url"
                  value={endpoint}
                  onChange={(event) => setEndpoint(event.target.value)}
                  placeholder="https://agent.example/a2a"
                  required
                  className={inputClass}
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor="ra-protocol">Protocol</Label>
                <Select
                  value={protocol}
                  onValueChange={(value) => {
                    // Ignore the hidden native select's '' (see external-runs).
                    const option = PROTOCOLS.find((item) => item.value === value)
                    if (option) changeProtocol(option.value)
                  }}
                >
                  <SelectTrigger id="ra-protocol" className={selectTriggerClass}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent className={selectContentClass}>
                    {PROTOCOLS.map((option) => (
                      <SelectItem key={option.value} value={option.value}>
                        {option.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <p className="text-xs text-brand-main-200">
                  Everstack agents and most deployed A2A servers use Legacy A2A.
                </p>
              </div>
              {protocol === 'a2a-1.0' && (
                <div className="space-y-2">
                  <Label htmlFor="ra-routing">Remote routing tenant (optional)</Label>
                  <Input
                    id="ra-routing"
                    value={routingTenant}
                    onChange={(event) => setRoutingTenant(event.target.value)}
                    maxLength={1024}
                    className={inputClass}
                  />
                  <p className="text-xs text-brand-main-200">
                    Only set this if the remote agent specifies a routing tenant.
                  </p>
                </div>
              )}
              <div className="space-y-2">
                <Label htmlFor="ra-token">
                  {editing?.has_credential ? 'Replace bearer token' : 'Bearer token (optional)'}
                </Label>
                <Input
                  id="ra-token"
                  type="password"
                  autoComplete="new-password"
                  disabled={clearToken}
                  value={token}
                  onChange={(event) => setToken(event.target.value)}
                  className={inputClass}
                />
                {editing?.has_credential ? (
                  <p className={`text-xs ${credentialChangeNeeded ? 'text-warning' : 'text-brand-main-200'}`}>
                    Leave blank to keep the saved credential. Changing the endpoint, protocol or routing
                    tenant requires replacing or removing it.
                  </p>
                ) : (
                  <p className="text-xs text-brand-main-200">
                    Tokens are only sent to https:// endpoints and need credential encryption configured on
                    the server.
                  </p>
                )}
              </div>
              {editing?.has_credential && (
                <div className="flex items-center gap-2">
                  <Checkbox
                    id="ra-clear-token"
                    checked={clearToken}
                    onCheckedChange={(value) => {
                      setClearToken(value === true)
                      if (value === true) setToken('')
                    }}
                  />
                  <Label htmlFor="ra-clear-token" className="cursor-pointer font-normal">
                    Remove the saved credential
                  </Label>
                </div>
              )}
              {upsert.isError && (
                <p role="alert" className="text-sm text-danger">
                  Could not save. {describeInteropError(upsert.error)}
                </p>
              )}
              <div className="flex justify-end gap-3 border-t border-brand-main-700 pt-4">
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => {
                    setOpen(false)
                    setToken('')
                  }}
                >
                  Cancel
                </Button>
                <Button
                  type="submit"
                  disabled={upsert.isPending || credentialChangeNeeded || !name.trim() || !endpoint.trim()}
                >
                  {upsert.isPending ? 'Saving…' : 'Save connection'}
                </Button>
              </div>
            </form>
          </DialogContent>
        </Dialog>
      </div>
    )
  },
)
