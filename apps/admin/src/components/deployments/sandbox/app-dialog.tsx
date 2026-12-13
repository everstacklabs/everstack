import { useState, type ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  ArrowUpRight,
  Check,
  CircleAlert,
  GitBranch,
  Globe,
  Loader2,
  Rocket,
  Terminal,
  Waypoints,
} from 'lucide-react'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import { usePermissions } from '@/hooks/auth/use-permissions'
import {
  sandboxApp,
  sandboxAppsEnabled,
  type AppAction,
  type AppStatus,
  type Release,
} from '@/server/sandbox-app'
import { replayBlock } from '@/lib/replay-privacy'
import { useActiveInstance, useSandboxContext } from './sandbox-context'
import { isSandboxRunning } from './lifecycle'
import { useDetectedPorts } from './ports-tab'

const { Dialog, DialogContent, DialogTitle, DialogDescription, Input } = ui
const sources = [
  { id: 'port', title: 'Running port', icon: Waypoints },
  { id: 'workspace', title: 'Workspace', icon: Terminal },
  { id: 'git', title: 'GitHub', icon: GitBranch },
] as const

export function DeployAppDialog({ sandboxId }: { sandboxId: string }) {
  const [open, setOpen] = useState(false)
  const { instance } = useActiveInstance()
  const canEdit = usePermissions().can('resource:edit')
  const capability = useQuery({
    queryKey: ['sandbox-app-capability', sandboxId],
    queryFn: ({ signal }) => sandboxAppsEnabled(sandboxId, signal),
    enabled: !!instance && canEdit,
    staleTime: 60_000,
    retry: false,
  })
  if (!instance || !canEdit || !capability.data) return null
  return (
    <>
      <Button size="sm" variant="outline" onClick={() => setOpen(true)}>
        <Rocket className="size-3.5" />
        Deploy
      </Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="max-h-[90dvh] w-[min(620px,calc(100vw-2rem))] overflow-y-auto">
          <DialogTitle>Deploy application</DialogTitle>
          <DialogDescription>
            Manage the public endpoint for {instance.name || sandboxId}.
          </DialogDescription>
          {open && (
            <AppPanel
              key={sandboxId}
              id={sandboxId}
              running={isSandboxRunning(instance)}
              session={instance.sessionId}
            />
          )}
        </DialogContent>
      </Dialog>
    </>
  )
}

function AppPanel({
  id,
  running,
  session,
}: {
  id: string
  running: boolean
  session: string
}) {
  const canDelete = usePermissions().can('resource:delete')
  const cache = useQueryClient()
  const key = ['sandbox-app', id]
  const status = useQuery({
    queryKey: key,
    queryFn: ({ signal }) => sandboxApp(id, undefined, signal),
    retry: false,
    refetchInterval: (q) =>
      q.state.data?.pending_release
        ? 2500
        : q.state.data?.published
          ? 15000
          : false,
  })
  const [view, show] = useState<
    'deploy' | 'overview' | 'domain' | 'remove' | 'rollback'
  >('overview')
  const [release, select] = useState<Release>()
  const update = useMutation({
    mutationFn: (action: AppAction) => sandboxApp(id, action),
    onMutate: () => cache.cancelQueries({ queryKey: key }),
    onSuccess: (data) => {
      cache.setQueryData(key, data)
      void cache.invalidateQueries({ queryKey: key })
      show('overview')
    },
  })
  const app = status.data
  if (!app)
    return status.error ? (
      <div role="alert" className="space-y-3 text-sm">
        {status.error.message}
        <Button
          className="ml-2"
          size="sm"
          variant="outline"
          onClick={() => void status.refetch()}
        >
          Retry
        </Button>
      </div>
    ) : (
      <p role="status" className="text-sm">
        Loading deployment…
      </p>
    )
  const fresh = !app.published && !app.pending_release && !app.history?.length
  const deploying = view === 'deploy' || fresh
  const pending = app.history?.find((r) => r.id === app.pending_release)
  const ready = app.targets?.filter((t) => t.ready).length
  const label =
    app.healthy === false ? 'Unhealthy' : app.published ? 'Live' : 'Offline'
  const act = (action: AppAction) => update.mutate(action)
  const back = () => {
    update.reset()
    show('overview')
  }
  const busy = update.isPending
  return (
    <div {...replayBlock} className="space-y-4 text-sm">
      {app.published && app.url && (
        <div className="rounded-lg border border-[var(--es-edge)] bg-brand-main-800/25 p-3">
          <div className="mb-2 flex flex-wrap items-center gap-2 text-xs">
            <span
              className={
                'size-2 rounded-full ' +
                (app.healthy === false ? 'bg-danger' : 'bg-success-solid')
              }
            />
            <strong>{label}</strong>· Port {app.port} ·{' '}
            {app.keep_running ? 'Always running' : 'Idle timer applies'}
            {ready != null && <span className="ml-auto">{ready} ready</span>}
          </div>
          <a
            href={app.url}
            target="_blank"
            rel="noopener noreferrer"
            className="flex items-center gap-2 break-all font-mono text-xs text-brand-main-50 underline underline-offset-2 decoration-[var(--es-edge-strong)] hover:decoration-current"
          >
            {app.url}
            <ArrowUpRight className="size-4 shrink-0" />
          </a>
          {app.domain && (
            <p className="mt-2 break-all text-xs">
              {app.domain} ·{' '}
              {app.domain_verified ? 'DNS verified' : 'Verification expired'}
            </p>
          )}
        </div>
      )}
      {pending && (
        <div
          role="status"
          className="flex items-center gap-2 rounded border border-[var(--es-edge)] p-3"
        >
          <Loader2 className="size-4 animate-spin" />
          {pending.state === 'queued'
            ? 'Queued'
            : 'Building and checking readiness'}{' '}
          · Port {pending.port}
        </div>
      )}
      {!running && (
        <p className="text-sm text-brand-main-300">
          Start the sandbox to deploy a new version.
        </p>
      )}
      {view === 'overview' && !fresh && (
        <>
          <div className="flex flex-wrap gap-2">
            <Button
              disabled={!running || !!pending || busy}
              onClick={() => {
                update.reset()
                show('deploy')
              }}
            >
              New deployment
            </Button>
            {app.published && (
              <Button
                disabled={busy}
                variant="outline"
                onClick={() => show('domain')}
              >
                <Globe className="size-4" />
                Custom domain
              </Button>
            )}
            {canDelete &&
              (app.published || app.pending_release || app.active_release) && (
                <Button
                  disabled={busy}
                  className="ml-auto"
                  variant="ghost"
                  onClick={() => show('remove')}
                >
                  Unpublish
                </Button>
              )}
          </div>
          {!!app.targets?.length && (
            <details>
              <summary className="cursor-pointer text-xs">
                Replicas · {ready} of {app.targets.length} ready
              </summary>
              {app.targets.map((t) => (
                <div
                  key={t.id}
                  className="mt-2 flex justify-between gap-2 text-xs"
                >
                  <code className="truncate">{t.id}</code>
                  <span>{t.ready ? 'Healthy' : t.detail || 'Starting'}</span>
                </div>
              ))}
            </details>
          )}
          {!!app.history?.length && (
            <div>
              <h4 className="mb-2 font-medium">Recent deployments</h4>
              {app.history.map((r) => (
                <div
                  key={r.id}
                  className="flex items-center gap-3 border-t border-[var(--es-edge)] py-3 text-xs"
                >
                  {r.state === 'failed' ? (
                    <CircleAlert className="size-4 shrink-0 text-danger" />
                  ) : (
                    <GitBranch className="size-4 shrink-0 text-brand-main-300" />
                  )}
                  <div className="min-w-0 flex-1">
                    <div className="truncate font-medium">
                      {r.repo?.replace('https://github.com/', '') ||
                        'Workspace'}{' '}
                      {r.commit?.slice(0, 8)} ·{' '}
                      {r.id === app.active_release
                        ? label
                        : r.state === 'live'
                          ? 'Retired'
                          : r.state}
                    </div>
                    <div className="mt-1 text-brand-main-300">
                      Port {r.port} · {new Date(r.created_at).toLocaleString()}
                    </div>
                    {r.detail && <p className="mt-1 text-danger">{r.detail}</p>}
                  </div>
                  {r.commit &&
                    r.id !== app.active_release &&
                    ['retired', 'live'].includes(r.state) && (
                      <Button
                        size="sm"
                        variant="outline"
                        disabled={!running || !!pending || busy}
                        onClick={() => {
                          select(r)
                          show('rollback')
                        }}
                      >
                        Roll back
                      </Button>
                    )}
                </div>
              ))}
            </div>
          )}
        </>
      )}
      {canDelete && view === 'remove' && (
        <div className="space-y-4">
          <p>
            Remove public access, disconnect the custom domain and cancel
            pending publication? The sandboxes and their processes keep running.
            Compute charges may continue.
          </p>
          <Actions back={back} busy={busy}>
            <Button disabled={busy} onClick={() => act('unpublish')}>
              Confirm unpublish
            </Button>
          </Actions>
        </div>
      )}
      {view === 'domain' && (
        <DomainForm app={app} act={act} back={back} busy={busy} />
      )}
      {view === 'rollback' && release && (
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault()
            act({
              rollback: release.id,
              public: true,
              port: Number(new FormData(e.currentTarget).get('port')),
            })
          }}
        >
          <p>
            Rebuild commit <code>{release.commit?.slice(0, 8)}</code> with its
            original commands and replica pool. Running compute is billed.
          </p>
          <Field title="Unused port">
            <Input
              name="port"
              type="number"
              required
              min={1024}
              max={65535}
              defaultValue={
                release.port === app.port ? undefined : release.port
              }
            />
          </Field>
          <Actions back={back} busy={busy}>
            <Button type="submit" disabled={busy}>
              Confirm rollback
            </Button>
          </Actions>
        </form>
      )}
      {deploying && running && (
        <LaunchForm
          id={id}
          session={session}
          app={app}
          act={act}
          busy={busy}
          back={fresh ? undefined : back}
        />
      )}
      {(update.error || status.error) && (
        <p role="alert" className="text-danger">
          {(update.error || status.error)?.message}
        </p>
      )}
    </div>
  )
}

type Controls = {
  act: (action: AppAction) => void
  busy: boolean
  back?: () => void
  app: AppStatus
}
function Field({ title, children }: { title: string; children: ReactNode }) {
  return (
    <label className="grid min-w-0 gap-1.5 text-xs font-medium">
      {title}
      {children}
    </label>
  )
}
function Actions({
  children,
  back,
  busy,
}: {
  children: ReactNode
  back?: () => void
  busy: boolean
}) {
  return (
    <div className="flex items-center justify-end gap-2 border-t border-[var(--es-edge)] pt-4">
      {back && (
        <Button type="button" disabled={busy} variant="outline" onClick={back}>
          Cancel
        </Button>
      )}
      {children}
    </div>
  )
}
function DomainForm({ app, busy, back, act }: Controls) {
  const [host, setHost] = useState(app.domain ?? '')
  const target = new URL(app.url!).hostname
  return (
    <form
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault()
        act({ domain: host.trim() })
      }}
    >
      <Field title="Custom hostname">
        <Input
          required
          placeholder="app.example.com"
          value={host}
          onChange={(e) => setHost(e.target.value)}
        />
      </Field>
      <p className="text-xs text-brand-main-300">
        Add both DNS records. Your operator must route the hostname to this
        gateway with a matching TLS certificate.
      </p>
      <div className="space-y-2 break-all rounded border border-[var(--es-edge)] p-3 font-mono text-xs">
        <p>
          CNAME {host || 'app.example.com'} → {target}
        </p>
        <p>
          TXT _everstack.{host || 'app.example.com'} → everstack=
          {target.split('.')[0]}
        </p>
      </div>
      <Actions busy={busy} back={back}>
        {app.domain && (
          <Button
            type="button"
            variant="ghost"
            disabled={busy}
            onClick={() => act({ domain: '' })}
          >
            Disconnect
          </Button>
        )}
        <Button type="submit" disabled={busy || !host.trim()}>
          Verify DNS
        </Button>
      </Actions>
    </form>
  )
}

function LaunchForm({
  id,
  session,
  app,
  busy,
  act,
  back,
}: Controls & { id: string; session: string }) {
  const current = app.history?.find((r) => r.id === app.active_release)
  const [source, setSource] = useState<(typeof sources)[number]['id']>(
    app.active_release ? (current?.repo ? 'git' : 'workspace') : 'port',
  )
  const [port, setPort] = useState('')
  const [keep, setKeep] = useState(app.keep_running ?? false)
  const [pool, setPool] = useState<string[]>(
    () => app.targets?.filter((t) => t.id !== id).map((t) => t.id) ?? [],
  )
  const [confirmed, confirm] = useState(false)
  const { instances } = useSandboxContext()
  const ports = useDetectedPorts(source === 'port' ? session : undefined)
  const managed = source !== 'port'
  const git = source === 'git'
  const peers = instances.filter(
    (s) =>
      s.id !== id &&
      !s.agentId &&
      !s.persistent &&
      ['running', 'sleeping'].includes(s.lifecycleState || s.status),
  )
  function submit(data: FormData) {
    const field = (name: string) => String(data.get(name) ?? '').trim()
    act({
      public: true,
      port: Number(port),
      health_path: field('health'),
      keep_running: managed || keep,
      ...(managed
        ? {
            source: {
              build: field('build'),
              start: field('start'),
              ...(git
                ? {
                    repo: field('repo'),
                    ref: field('ref') || 'HEAD',
                    pool,
                    minimum: Number(field('min')) || 1,
                    rpm: Number(field('rpm')) || 600,
                  }
                : {}),
            },
          }
        : {}),
    })
  }
  return (
    <form
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (confirmed) submit(new FormData(e.currentTarget))
      }}
    >
      <fieldset className="space-y-4" disabled={busy}>
        <div
          className={
            'grid gap-2 ' + (app.active_release ? 'grid-cols-2' : 'grid-cols-3')
          }
        >
          {sources
            .filter((s) => !app.active_release || s.id !== 'port')
            .map(({ id, title, icon: Icon }) => (
              <button
                className={
                  'flex flex-col items-center gap-1.5 rounded-lg border p-3 text-xs sm:flex-row sm:justify-center ' +
                  (source === id
                    ? 'border-[var(--es-edge-strong)] bg-[var(--es-press)] text-brand-main-50'
                    : 'border-[var(--es-edge)] text-brand-main-300 hover:bg-[var(--es-hover)]')
                }
                type="button"
                key={id}
                aria-pressed={source === id}
                onClick={() => {
                  setSource(id)
                  confirm(false)
                }}
              >
                <Icon className="size-4" />
                {title}
              </button>
            ))}
        </div>
        {git && (
          <div className="grid gap-3 sm:grid-cols-[2fr_1fr]">
            <Field title="Public GitHub repository">
              <Input
                name="repo"
                type="url"
                required
                defaultValue={current?.repo}
                placeholder="https://github.com/org/app"
              />
            </Field>
            <Field title="Branch, tag or SHA">
              <Input
                name="ref"
                defaultValue={current?.ref}
                placeholder="HEAD"
              />
            </Field>
          </div>
        )}
        {managed ? (
          <>
            <p className="text-xs text-brand-main-300">
              {git
                ? 'Each machine checks out the same commit.'
                : 'Runs from /workspace in this sandbox.'}{' '}
              Use PORT in your app. Commands are saved with the release. Keep
              secrets out of them.
            </p>
            <Field title="Build command (optional)">
              <Input
                name="build"
                maxLength={1024}
                placeholder="npm ci && npm run build"
              />
            </Field>
            <Field title="Start command">
              <Input
                name="start"
                required
                maxLength={512}
                defaultValue="npm start"
              />
            </Field>
          </>
        ) : (
          <div className="space-y-2">
            <p className="text-xs text-brand-main-300">
              Publish an HTTP server already listening inside this sandbox.
            </p>
            {ports.data
              ?.filter((p) => p.port >= 1024 && p.port !== 8080)
              .map((p) => (
                <Button
                  type="button"
                  className="mr-2"
                  size="sm"
                  variant="outline"
                  key={p.port}
                  onClick={() => setPort(String(p.port))}
                >
                  {p.process} · {p.port}
                </Button>
              ))}
          </div>
        )}
        <div className="grid grid-cols-2 gap-3">
          <Field title={managed ? 'Unused port' : 'HTTP port'}>
            <Input
              type="number"
              required
              min={1024}
              max={65535}
              value={port}
              onChange={(e) => setPort(e.target.value)}
              placeholder={app.port === 3000 ? '3001' : '3000'}
            />
          </Field>
          <Field title="Health check path">
            <Input
              name="health"
              required
              pattern="/.*"
              defaultValue={app.health_path || '/'}
            />
          </Field>
        </div>
        {port &&
          (Number(port) === 8080 ||
            (managed && app.published && Number(port) === app.port)) && (
            <p role="alert" className="text-xs text-danger">
              Choose a different port. This one is already in use or reserved.
            </p>
          )}
        {git && (
          <details className="text-xs">
            <summary className="cursor-pointer font-medium">
              Autoscaling · up to {pool.length + 1} sandboxes
            </summary>
            <p className="my-2 text-brand-main-300">
              Select dedicated replicas only. Everstack can run code, wake and
              put these sandboxes to sleep. All running replicas incur charges.
            </p>
            {!peers.length && (
              <p>Add another dedicated sandbox to enable failover.</p>
            )}
            {pool
              .filter((key) => !peers.some((p) => p.id === key))
              .map((key) => (
                <button
                  key={key}
                  className="block py-1 underline"
                  type="button"
                  onClick={() => {
                    setPool(pool.filter((x) => x !== key))
                    confirm(false)
                  }}
                >
                  Remove unavailable replica {key}
                </button>
              ))}
            {peers.map((p) => (
              <label key={p.id} className="flex items-center gap-2 py-1">
                <input
                  type="checkbox"
                  disabled={!pool.includes(p.id) && pool.length >= 7}
                  checked={pool.includes(p.id)}
                  onChange={(e) => {
                    setPool(
                      e.target.checked
                        ? [...pool, p.id]
                        : pool.filter((x) => x !== p.id),
                    )
                    confirm(false)
                  }}
                />
                {p.name || p.id}
              </label>
            ))}
            {!!pool.length && (
              <div className="mt-3 grid grid-cols-2 gap-3">
                <Field title="Minimum running">
                  <Input
                    type="number"
                    name="min"
                    min={1}
                    max={pool.length + 1}
                    defaultValue={current?.minimum ?? 1}
                  />
                </Field>
                <Field title="Requests/min per replica">
                  <Input
                    type="number"
                    name="rpm"
                    min={1}
                    max={1000000}
                    defaultValue={current?.rpm ?? 600}
                  />
                </Field>
              </div>
            )}
          </details>
        )}
        <label className="flex gap-2 text-xs">
          <input
            type="checkbox"
            disabled={managed}
            checked={managed || keep}
            onChange={(e) => setKeep(e.target.checked)}
          />
          Keep running between visits. Running compute is billed.
        </label>
        <label className="flex gap-2 text-xs">
          <input
            type="checkbox"
            required
            checked={confirmed}
            onChange={(e) => confirm(e.target.checked)}
          />
          Anyone with the URL can reach this app.
        </label>
      </fieldset>
      <Actions busy={busy} back={back}>
        <Button
          type="submit"
          disabled={
            !confirmed ||
            busy ||
            !port ||
            Number(port) === 8080 ||
            (managed && app.published && Number(port) === app.port)
          }
        >
          {busy ? (
            <Loader2 className="size-4 animate-spin" />
          ) : (
            <Check className="size-4" />
          )}
          Deploy publicly
        </Button>
      </Actions>
    </form>
  )
}
