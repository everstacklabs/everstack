/**
 * New deployment, as a page: where the code comes from, how it is built and
 * started, the port it listens on and, for a repository, the sandboxes it
 * may scale across. The same page redeploys an earlier deployment (its
 * source and settings filled in) and rolls back to one (its commit pinned,
 * only the port to choose).
 *
 * Nothing is sent until Deploy.
 */
import { useMemo, useState, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { SkelRows } from '@everstack/ui/rows'
import { BranchPicker, RepositoryPicker } from '@/components/github/repository-field'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ListError } from '@/components/layout/shell/list-error'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { getCloudBillingUrl, isCloudManaged } from '@/lib/cloud-mode'
import { privateRepoPlanName } from '@/lib/private-repo-plan'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import type { AppAction, AppStatus, Release } from '@/server/sandbox-app'
import { isSandboxRunning } from '../lifecycle'
import { useDetectedPorts } from '../ports-tab'
import { useActiveInstance, useSandboxContext } from '../sandbox-context'
import { CARD } from '../settings-rows'
import { commitTitle, isCurrent, refWords, releaseKind, repoName, shortSha } from './release-model'
import { Status } from './status'
import { useDeployCapabilities, useDeployment, useDeploymentAction, useDeployments } from './use-deployments'

const { Checkbox, Input } = ui

type SourceKind = 'git' | 'workspace' | 'port'

const SOURCES: { id: SourceKind; title: string; line: string; icon: string }[] = [
  { id: 'git', title: 'GitHub repository', line: 'Check out a commit, build it and start it.', icon: 'mdi:github' },
  { id: 'workspace', title: 'Workspace', line: 'Run a command from /workspace in this sandbox.', icon: 'lucide:terminal' },
  { id: 'port', title: 'Running port', line: 'Publish a server that is already listening.', icon: 'lucide:waypoints' },
]

const FIELD = 'h-8 text-[13px]'
const META = 'text-brand-main-400'

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section aria-label={title} className="min-w-0">
      <h2 className="mb-2.5 text-[13px] font-medium text-brand-main-200">{title}</h2>
      <div className={cn(CARD, 'space-y-4 p-4')}>{children}</div>
    </section>
  )
}

function Field({ label, hint, children, className }: { label: string; hint?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <label className={cn('flex min-w-0 flex-col gap-1', className)}>
      <span className={cn('text-xs', META)}>{label}</span>
      {children}
      {hint && <span className={cn('text-xs', META)}>{hint}</span>}
    </label>
  )
}

function Check({ checked, onChange, disabled, label, children }: { checked: boolean; onChange: (next: boolean) => void; disabled?: boolean; label: string; children: ReactNode }) {
  return (
    <label className="flex items-start gap-2.5 text-[13px] text-brand-main-100">
      <Checkbox checked={checked} disabled={disabled} onCheckedChange={(value) => onChange(value === true)} aria-label={label} className="mt-0.5" />
      <span className="min-w-0">{children}</span>
    </label>
  )
}

/** The page's frame: a title, a line about it, the form, and Deploy kept in reach. */
function Frame({ title, sub, children }: { title: string; sub: ReactNode; children: ReactNode }) {
  return (
    <div className="min-h-0 flex-1 overflow-auto">
      <div className="flex min-h-full max-w-[46rem] flex-col px-4 pt-6 md:px-6">
        <h1 className="font-head text-[22px] font-semibold leading-7 tracking-tight text-brand-main-50">{title}</h1>
        <p className={cn('mt-1.5 text-sm leading-[21px]', META)}>{sub}</p>
        {children}
      </div>
    </div>
  )
}

/** Why the deployment cannot be sent yet, in a sentence; empty when it can. */
function portProblem(port: string, managed: boolean, app: AppStatus): string {
  if (!port) return 'Choose a port.'
  const n = Number(port)
  if (!Number.isInteger(n) || n < 1024 || n > 65535) return 'Ports run from 1024 to 65535.'
  if (n === 8080) return 'Port 8080 is reserved. Choose another.'
  if (managed && app.published && n === app.port) return `Port ${n} is serving the current deployment. Choose an unused one.`
  return ''
}

export function DeploymentNew({
  sandboxId,
  fromId,
  rollbackId,
  onDone,
  onCancel,
}: {
  sandboxId: string
  /** Redeploy: start from this deployment's source and settings. */
  fromId?: string
  /** Roll back: rebuild this release's commit. */
  rollbackId?: string
  /** After Deploy: the new deployment's id, when the gateway names one. */
  onDone: (releaseId: string | undefined) => void
  onCancel: () => void
}) {
  const capabilities = useDeployCapabilities(sandboxId)
  const deployments = useDeployments(sandboxId)
  const wanted = rollbackId ?? fromId
  // A deployment named in the address may be on an older page.
  const named = useDeployment(sandboxId, wanted ?? '')
  const { instance, loading: instanceLoading } = useActiveInstance()
  const canEdit = usePermissions().can('resource:edit')

  if (capabilities.data && !capabilities.data.enabled) {
    return (
      <ListEmpty icon="lucide:rocket" title="Deployments are not available here">
        Application hosting is not turned on for this gateway.
      </ListEmpty>
    )
  }
  if (deployments.error && !deployments.app) {
    return <ListError title="Couldn't load deployments" error={deployments.error} onRetry={deployments.refetch} retrying={deployments.isFetching} />
  }
  if (!deployments.app || !capabilities.data || instanceLoading || (wanted && named.searching)) {
    return <SkelRows count={4} label="Loading" lines={1} meta flush className="es-rule-b" />
  }
  if (!canEdit) {
    return (
      <ListEmpty icon="lucide:lock" title="Your role can't deploy">
        Deploying needs a role that can edit resources. Ask an admin of this workspace.
      </ListEmpty>
    )
  }
  if (wanted && !named.release) {
    return (
      <ListEmpty icon="lucide:search" title="That deployment is not in this sandbox's history" action={<Button variant="outline" onClick={onCancel}>All deployments</Button>}>
        It may belong to another sandbox, or the application was unpublished and started again.
      </ListEmpty>
    )
  }

  const app = deployments.app
  const current = deployments.releases.find((release) => isCurrent(release, app))
  const common = {
    sandboxId,
    app,
    running: !!instance && isSandboxRunning(instance),
    session: instance?.sessionId,
    onDone,
    onCancel,
  }
  if (rollbackId && named.release) return <RollbackForm {...common} release={named.release} />
  return (
    <DeployForm
      {...common}
      key={fromId ?? 'new'}
      // Redeploy starts from the named deployment; a new one from what is live.
      seed={named.release ?? current}
      redeploy={!!fromId}
      current={current}
      managedReleases={capabilities.data.managedReleases}
      privateRepos={capabilities.data.privateRepoDeploy}
    />
  )
}

type FormCommon = {
  sandboxId: string
  app: AppStatus
  running: boolean
  session: string | undefined
  onDone: (releaseId: string | undefined) => void
  onCancel: () => void
}

/** What keeps Deploy from being pressed that the form itself cannot fix; empty when nothing does. */
function blockedReason(app: AppStatus, running: boolean): string {
  if (!running) return 'Start the sandbox to deploy.'
  if (app.pending_release) return 'A deployment is in progress. Wait for it to finish, or unpublish to cancel it.'
  return ''
}

function Footer({ label, busy, disabled, note, error, onCancel }: { label: string; busy: boolean; disabled: boolean; note: ReactNode; error?: Error | null; onCancel: () => void }) {
  return (
    <>
      {error && (
        <p role="alert" className="mt-5 rounded-md border border-danger-border bg-danger-surface px-3.5 py-3 text-[13px] text-danger">
          {error.message}
        </p>
      )}
      {/* Deploy stays in reach however tall the form or short the window. */}
      <div className="sticky bottom-0 mt-auto flex flex-wrap items-center gap-x-3.5 gap-y-2 bg-[var(--es-raised-bg)] pb-6 pt-6">
        <Button type="submit" disabled={disabled || busy}>
          {busy ? <Iconify.Icon aria-hidden icon="lucide:loader-circle" className="size-3.5 animate-spin" /> : <Iconify.Icon aria-hidden icon="lucide:rocket" className="size-3.5" />}
          {busy ? 'Deploying' : label}
        </Button>
        <Button type="button" variant="transparent" className="text-brand-main-300" disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
        <p className={cn('min-w-0 text-[13px]', META)}>{note}</p>
      </div>
    </>
  )
}

function DeployForm({
  sandboxId,
  app,
  running,
  session,
  seed,
  redeploy,
  current,
  managedReleases,
  privateRepos,
  onDone,
  onCancel,
}: FormCommon & {
  seed: Release | undefined
  redeploy: boolean
  current: Release | undefined
  managedReleases: boolean
  privateRepos: boolean
}) {
  const seedKind = seed ? releaseKind(seed) : undefined
  // A managed release owns the route; a port can only be published while none does.
  const portAllowed = !current || releaseKind(current) === 'running_port'
  const choices = SOURCES.filter((source) => (source.id === 'port' ? portAllowed : managedReleases))
  const first: SourceKind =
    seedKind === 'github' && managedReleases ? 'git' : seedKind === 'workspace' && managedReleases ? 'workspace' : managedReleases && !portAllowed ? 'git' : portAllowed ? 'port' : 'git'
  const [source, setSource] = useState<SourceKind>(choices.some((choice) => choice.id === first) ? first : (choices[0]?.id ?? 'port'))
  const [repo, setRepo] = useState(seedKind === 'github' ? (seed?.repo ?? '') : '')
  const [installationId, setInstallationId] = useState(seedKind === 'github' ? (seed?.installation_id ?? 0) : 0)
  const [ref, setRef] = useState(seedKind === 'github' && seed?.ref && seed.ref !== 'HEAD' ? seed.ref : '')
  const [build, setBuild] = useState(seed?.build ?? '')
  const [start, setStart] = useState(seed?.start || 'npm start')
  const [port, setPort] = useState('')
  const [health, setHealth] = useState(seed?.health_path || app.health_path || '/')
  const [keep, setKeep] = useState(app.keep_running ?? false)
  const [pool, setPool] = useState<string[]>(() => app.targets?.filter((target) => target.id !== sandboxId).map((target) => target.id) ?? [])
  const [minimum, setMinimum] = useState(String(seed?.minimum || 1))
  const [rpm, setRpm] = useState(String(seed?.rpm || 600))
  const [confirmed, setConfirmed] = useState(false)
  const { instances } = useSandboxContext()
  const ports = useDetectedPorts(source === 'port' ? session : undefined)
  const deploy = useDeploymentAction(sandboxId)

  const managed = source !== 'port'
  const git = source === 'git'
  // Dedicated sandboxes that can serve as replicas: not an agent's, not persistent, up or asleep.
  const peers = useMemo(
    () => instances.filter((item) => item.id !== sandboxId && !item.agentId && !item.persistent && ['running', 'sleeping'].includes(item.lifecycleState || item.status)),
    [instances, sandboxId],
  )
  const gone = pool.filter((id) => !peers.some((peer) => peer.id === id))
  const pick = (next: SourceKind) => {
    setSource(next)
    setConfirmed(false)
    deploy.reset()
  }

  const blocked = blockedReason(app, running)
  const problem =
    (git && !repo.trim() && 'Choose a repository.') ||
    (managed && !start.trim() && 'Give a start command.') ||
    portProblem(port, managed, app) ||
    (!health.startsWith('/') && 'The health check path starts with /.') ||
    (!confirmed && 'Confirm that the address is public.') ||
    ''

  const submit = (event: { preventDefault: () => void }) => {
    event.preventDefault()
    if (blocked || problem) return
    const action: AppAction = {
      public: true,
      port: Number(port),
      health_path: health.trim(),
      keep_running: managed || keep,
      ...(managed
        ? {
            source: {
              build: build.trim(),
              start: start.trim(),
              ...(git
                ? {
                    repo: repo.trim(),
                    ref: ref.trim() || 'HEAD',
                    ...(installationId > 0 ? { installation_id: installationId } : {}),
                    pool,
                    minimum: Number(minimum) || 1,
                    rpm: Number(rpm) || 600,
                  }
                : {}),
            },
          }
        : {}),
    }
    deploy.mutate(action, { onSuccess: (data) => onDone(data.pending_release || data.active_release) })
  }

  const busy = deploy.isPending
  return (
    <form onSubmit={submit} className="flex min-h-0 flex-1 flex-col" noValidate>
      <Frame
        title={redeploy ? 'Redeploy' : 'New deployment'}
        sub={
          redeploy && seed
            ? `The source and settings of ${shortSha(seed) || 'that deployment'}, ready to deploy again. The branch is checked out fresh, so it builds the newest commit.`
            : 'Build and start an application in this sandbox and publish it at a public address.'
        }
      >
        <fieldset disabled={busy} className="mt-6 min-w-0 space-y-7">
          <Section title="Source">
            <div role="radiogroup" aria-label="Source" className={cn('grid gap-2', choices.length === 3 ? 'sm:grid-cols-3' : choices.length === 2 ? 'sm:grid-cols-2' : '')}>
              {choices.map((choice) => {
                const on = source === choice.id
                return (
                  <button
                    key={choice.id}
                    type="button"
                    role="radio"
                    aria-checked={on}
                    onClick={() => pick(choice.id)}
                    className={cn(
                      'flex min-w-0 flex-col gap-1 rounded-md px-3 py-2.5 text-left outline-none transition-colors focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
                      on
                        ? 'bg-[var(--es-press)] text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]'
                        : 'text-brand-main-300 shadow-[inset_0_0_0_0.5px_var(--es-edge)] hover:bg-[var(--es-hover)] hover:text-brand-main-50',
                    )}
                  >
                    <span className="flex items-center gap-2 text-[13px] font-medium">
                      <Iconify.Icon aria-hidden icon={choice.icon} className="size-3.5 shrink-0" />
                      {choice.title}
                    </span>
                    <span className={cn('text-xs', META)}>{choice.line}</span>
                  </button>
                )
              })}
            </div>
            {!managedReleases && (
              <p className={cn('text-xs', META)}>
                Deploying from a repository or the workspace needs a Firecracker sandbox. This one can publish a port that is already listening.
              </p>
            )}
            {managedReleases && !portAllowed && (
              <p className={cn('text-xs', META)}>A built release is serving this application, so a running port cannot take its place. Unpublish first to publish a port.</p>
            )}

            {git && (
              <>
                <Field label="Repository">
                  <RepositoryPicker
                    value={repo}
                    installationId={installationId}
                    privateRepos={{
                      allowed: privateRepos,
                      hint: `${privateRepoPlanName()} plan`,
                      upgradeUrl: isCloudManaged() ? getCloudBillingUrl() : '/settings/billing',
                    }}
                    onChange={(picked) => {
                      setRepo(picked.url)
                      setInstallationId(picked.installationId)
                      setRef(picked.defaultBranch)
                    }}
                    onUrlChange={(url) => {
                      setRepo(url)
                      setInstallationId(0)
                    }}
                    urlPlaceholder="https://github.com/owner/repo"
                    urlHint="A public repository, cloned without your GitHub account."
                    missingAccount="Connect it in Settings, Integrations, to pick from your repositories. A public repository can be deployed from its URL."
                  />
                </Field>
                {repo.trim() && (
                  <Field label="Branch, tag or SHA" hint="Every machine checks out the same commit.">
                    <BranchPicker allowRef installationId={installationId} repo={repo} value={ref} onChange={setRef} />
                  </Field>
                )}
              </>
            )}
            {source === 'workspace' && <p className={cn('text-xs', META)}>Runs from /workspace in this sandbox, with the files as they are when it starts.</p>}
            {source === 'port' && (
              <div className="space-y-2">
                <p className={cn('text-xs', META)}>Publish an HTTP server already listening inside this sandbox. Nothing is built or restarted.</p>
                {!!ports.data?.filter((item) => item.port >= 1024 && item.port !== 8080).length && (
                  <div className="flex flex-wrap gap-1.5" aria-label="Listening ports">
                    {ports.data
                      .filter((item) => item.port >= 1024 && item.port !== 8080)
                      .map((item) => (
                        <button
                          key={item.port}
                          type="button"
                          aria-pressed={port === String(item.port)}
                          onClick={() => setPort(String(item.port))}
                          className={cn(
                            'inline-flex h-7 items-center gap-1.5 rounded-md px-2 text-xs outline-none transition-colors focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
                            port === String(item.port)
                              ? 'bg-[var(--es-press)] text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]'
                              : 'text-brand-main-200 shadow-[inset_0_0_0_0.5px_var(--es-edge)] hover:bg-[var(--es-hover)]',
                          )}
                        >
                          <span {...replayMask}>{item.process}</span>
                          <span className="font-mono tabular-nums text-brand-main-400">{item.port}</span>
                        </button>
                      ))}
                  </div>
                )}
              </div>
            )}
          </Section>

          {managed && (
            <Section title="Build and start">
              <Field label="Build command (optional)">
                <Input {...replayMask} value={build} onChange={(event) => setBuild(event.target.value)} maxLength={1024} placeholder="npm ci && npm run build" spellCheck={false} className={cn(FIELD, 'font-mono')} />
              </Field>
              <Field label="Start command" hint="Your app listens on PORT. Commands are saved with the release, so keep secrets out of them.">
                <Input {...replayMask} value={start} onChange={(event) => setStart(event.target.value)} maxLength={512} spellCheck={false} className={cn(FIELD, 'font-mono')} />
              </Field>
            </Section>
          )}

          <Section title="Endpoint">
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={managed ? 'Unused port' : 'HTTP port'}>
                <Input
                  type="number"
                  inputMode="numeric"
                  min={1024}
                  max={65535}
                  value={port}
                  onChange={(event) => setPort(event.target.value)}
                  placeholder={app.port === 3000 ? '3001' : '3000'}
                  className={cn(FIELD, 'font-mono tabular-nums')}
                />
              </Field>
              <Field label="Health check path">
                <Input value={health} onChange={(event) => setHealth(event.target.value)} spellCheck={false} className={cn(FIELD, 'font-mono')} />
              </Field>
            </div>
            <Check checked={managed || keep} disabled={managed} onChange={setKeep} label="Keep running between visits">
              Keep running between visits. <span className={META}>Running compute is billed.{managed ? ' A built release always keeps running.' : ''}</span>
            </Check>
          </Section>

          {git && (
            <Section title="Scaling">
              <p className={cn('text-xs', META)}>
                Add dedicated sandboxes as replicas. Everstack runs your code on them, and wakes and sleeps them with traffic. Every running replica is billed.
              </p>
              {peers.length === 0 && gone.length === 0 && <p className="text-[13px] text-brand-main-200">No other dedicated sandbox is running. Start one to add a replica.</p>}
              {gone.map((id) => (
                <div key={id} className="flex items-center justify-between gap-3 text-[13px]">
                  <span className="min-w-0 truncate text-brand-main-300">
                    <span className="font-mono" {...replayMask}>{id}</span> is no longer available
                  </span>
                  <button type="button" onClick={() => { setPool(pool.filter((item) => item !== id)); setConfirmed(false) }} className="shrink-0 text-xs text-brand-main-100 underline decoration-dashed decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50">
                    Remove
                  </button>
                </div>
              ))}
              {peers.map((peer) => (
                <Check
                  key={peer.id}
                  label={`Use ${peer.name || peer.id} as a replica`}
                  checked={pool.includes(peer.id)}
                  disabled={!pool.includes(peer.id) && pool.length >= 7}
                  onChange={(on) => {
                    setPool(on ? [...pool, peer.id] : pool.filter((item) => item !== peer.id))
                    setConfirmed(false)
                  }}
                >
                  <span {...replayMask}>{peer.name || peer.id}</span>
                </Check>
              ))}
              {pool.length > 0 && (
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field label="Minimum running">
                    <Input type="number" min={1} max={pool.length + 1} value={minimum} onChange={(event) => setMinimum(event.target.value)} className={cn(FIELD, 'font-mono tabular-nums')} />
                  </Field>
                  <Field label="Requests a minute per replica">
                    <Input type="number" min={1} max={1000000} value={rpm} onChange={(event) => setRpm(event.target.value)} className={cn(FIELD, 'font-mono tabular-nums')} />
                  </Field>
                </div>
              )}
            </Section>
          )}

          <Check checked={confirmed} onChange={setConfirmed} label="Anyone with the URL can reach this app">
            Anyone with the URL can reach this app.
          </Check>
        </fieldset>
        <Footer
          label="Deploy"
          busy={busy}
          disabled={!!blocked || !!problem}
          error={deploy.error}
          onCancel={onCancel}
          note={blocked || (problem || (git && pool.length > 0 ? `Deploys to this sandbox and ${pool.length} ${pool.length === 1 ? 'replica' : 'replicas'}.` : 'Ready to deploy.'))}
        />
      </Frame>
    </form>
  )
}

/** Roll back: the release's commit, commands and replicas are fixed; only the port is chosen. */
function RollbackForm({ sandboxId, app, running, release, onDone, onCancel }: FormCommon & { release: Release }) {
  const [port, setPort] = useState(release.port && release.port !== app.port ? String(release.port) : '')
  const [confirmed, setConfirmed] = useState(false)
  const deploy = useDeploymentAction(sandboxId)
  const blocked = blockedReason(app, running)
  const problem = portProblem(port, true, app) || (!confirmed && 'Confirm that the address is public.') || ''
  const title = commitTitle(release)
  return (
    <form
      noValidate
      className="flex min-h-0 flex-1 flex-col"
      onSubmit={(event) => {
        event.preventDefault()
        if (blocked || problem) return
        deploy.mutate({ rollback: release.id, public: true, port: Number(port) }, { onSuccess: (data) => onDone(data.pending_release || data.active_release) })
      }}
    >
      <Frame title="Roll back" sub="Rebuild an earlier release from its pinned commit, with the commands and replicas it had. The current release keeps serving until this one is ready.">
        <fieldset disabled={deploy.isPending} className="mt-6 min-w-0 space-y-7">
          <Section title="Release">
            <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
              <Status name="retired" />
              <span className="font-mono text-sm font-medium text-brand-main-50">{shortSha(release)}</span>
              <span className="min-w-0 truncate text-sm text-brand-main-200" {...replayMask}>{title || repoName(release.repo)}</span>
            </div>
            <p className={cn('text-xs', META)}>
              <span {...replayMask}>{repoName(release.repo)}</span>
              {refWords(release) && <> · {refWords(release)}</>}
              {release.start && (
                <>
                  {' '}· starts with <span className="font-mono" {...replayMask}>{release.start}</span>
                </>
              )}
            </p>
          </Section>
          <Section title="Endpoint">
            <Field label="Unused port" className="max-w-56" hint="The rebuilt release starts beside the current one, so it needs a port of its own.">
              <Input type="number" inputMode="numeric" min={1024} max={65535} value={port} onChange={(event) => setPort(event.target.value)} placeholder={app.port === 3000 ? '3001' : '3000'} className={cn(FIELD, 'font-mono tabular-nums')} />
            </Field>
          </Section>
          <Check checked={confirmed} onChange={setConfirmed} label="Anyone with the URL can reach this app">
            Anyone with the URL can reach this app. <span className={META}>Running compute is billed.</span>
          </Check>
        </fieldset>
        <Footer label="Roll back" busy={deploy.isPending} disabled={!!blocked || !!problem} error={deploy.error} onCancel={onCancel} note={blocked || (problem || `Rebuilds ${shortSha(release)}.`)} />
      </Frame>
    </form>
  )
}
