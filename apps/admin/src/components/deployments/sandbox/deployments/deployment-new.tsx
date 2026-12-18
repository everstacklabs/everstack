/**
 * New deployment, as a page: where the code comes from, how it is built and
 * started, and, for web services, the endpoint and scaling settings.
 * Named deployments keep their recorded service type.
 *
 * Nothing is sent until Deploy.
 */
import { useHostingRedesign } from '@/lib/hosting-redesign'
import { Lock, Rocket, Search } from 'lucide-react'
import { useId, useMemo, useState } from 'react'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { SkelRows } from '@everstack/ui/rows'
import { BranchPicker, RepositoryPicker } from '@/components/github/repository-field'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ListError } from '@/components/layout/shell/list-error'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { getCloudBillingUrl, isCloudManaged } from '@/lib/cloud-mode'
import { cloneInstallationId, privateRepoPlanName } from '@/lib/private-repo-plan'
import { replayBlock, replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import type { AppStatus, Release } from '@/server/sandbox-app'
import { isSandboxRunning } from '../lifecycle'
import { useDetectedPorts } from '../ports-tab'
import { useActiveInstance, useSandboxContext } from '../sandbox-context'
import { blockedReason, commitTitle, isCurrent, isWorkerApp, isWorkerRelease, portProblem, refWords, releaseKind, releaseStatus, repeatEndpoint, repoName, shortSha } from './release-model'
import { Check, Field, FIELD, FormFooter, Frame, META, Section } from './page-parts'
import { Status } from './status'
import { useAppVariables } from './use-app-variables'
import { useDeployCapabilities, useDeployment, useReleaseSubmit } from './use-deployments'
import { ReloadVariables, VariableEditor } from './variable-editor'

const { Input } = ui

type SourceKind = 'git' | 'workspace' | 'port'

const SOURCES: { id: SourceKind; title: string; line: string; icon: string }[] = [
  { id: 'git', title: 'GitHub repository', line: 'Check out a commit, build it and start it.', icon: 'mdi:github' },
  { id: 'workspace', title: 'Workspace', line: 'Run a command from /workspace in this sandbox.', icon: 'lucide:terminal' },
  { id: 'port', title: 'Running port', line: 'Publish a server that is already listening.', icon: 'lucide:waypoints' },
]

const SERVICES = [
  { id: 'web', title: 'Web service', line: 'Serve HTTP requests at a public address.', icon: 'lucide:globe' },
  { id: 'worker', title: 'Worker', line: 'Run a private background process.', icon: 'lucide:terminal' },
] as const

function ChoiceGroup<T extends string>({ service, choices, value, onChange }: {
  service?: boolean
  choices: readonly { id: T; title: string; line: string; icon: string }[]
  value: T
  onChange: (id: T) => void
}) {
  const group = useId()
  const redesign = useHostingRedesign()
  return (
    <div role="radiogroup" aria-label={service ? 'Service type' : 'Source'} className={cn('grid gap-2', choices.length === 3 ? 'sm:grid-cols-3' : choices.length === 2 ? 'sm:grid-cols-2' : '')}>
      {choices.map((choice) => {
        const on = value === choice.id
        const className = cn(
          'flex min-w-0 flex-col gap-1 rounded-md px-3 py-2.5 text-left transition-colors',
          redesign
            ? 'cursor-pointer focus-within:ring-2 focus-within:ring-[var(--es-focus)]'
            : 'outline-none focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
          on
            ? 'bg-[var(--es-press)] text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]'
            : 'text-brand-main-300 shadow-[inset_0_0_0_0.5px_var(--es-edge)] hover:bg-[var(--es-hover)] hover:text-brand-main-50',
        )
        const content = (
          <>
            <span className="flex items-center gap-2 text-[13px] font-medium">
              <Iconify.Icon aria-hidden icon={choice.icon} className="size-3.5 shrink-0" />
              {choice.title}
            </span>
            <span className={cn('text-xs', META)}>{choice.line}</span>
          </>
        )
        return redesign ? (
          <label key={choice.id} className={className}>
            <input type="radio" name={group} className="sr-only" checked={on} onChange={() => onChange(choice.id)} />
            {content}
          </label>
        ) : (
          <button key={choice.id} type="button" role="radio" aria-checked={on} onClick={() => onChange(choice.id)} className={className}>
            {content}
          </button>
        )
      })}
    </div>
  )
}

export function DeploymentNew({
  sandboxId,
  fromId,
  rollbackId,
  worker: requestedWorker,
  databaseId: requestedDatabase,
  onDone,
  onCancel,
}: {
  sandboxId: string
  /** Redeploy: start from this deployment's source and settings. */
  fromId?: string
  /** Roll back: rebuild this release's commit. */
  rollbackId?: string
  worker?: boolean
  databaseId?: string
  /** After Deploy: the new deployment's id, when the gateway names one. */
  onDone: (releaseId: string | undefined) => void
  onCancel: () => void
}) {
  const redesign = useHostingRedesign()
  const worker = redesign ? requestedWorker : undefined
  const databaseId = redesign ? requestedDatabase : undefined
  const capabilities = useDeployCapabilities(sandboxId)
  const wanted = rollbackId ?? fromId
  // A deployment named in the address is read on its own: it may be far back in history.
  const named = useDeployment(sandboxId, wanted ?? '')
  const { instance, loading: instanceLoading } = useActiveInstance()
  const permissions = usePermissions()

  if (capabilities.error && !capabilities.data) {
    return <ListError title="Couldn't load deployment settings" error={capabilities.error} onRetry={capabilities.refetch} retrying={capabilities.isFetching} />
  }
  if (capabilities.data && !capabilities.data.enabled) {
    return (
      <ListEmpty icon={Rocket} title="Deployments are not available here">
        Application hosting is not turned on for this gateway.
      </ListEmpty>
    )
  }
  if (named.error && !named.app) {
    return <ListError title="Couldn't load deployments" error={named.error} onRetry={named.refetch} retrying={named.isFetching} />
  }
  if (wanted && named.error && !named.release) {
    return <ListError title="Couldn't load that deployment" error={named.error} onRetry={named.refetch} retrying={named.isFetching} />
  }
  if (!named.app || !capabilities.data || instanceLoading || permissions.isLoading || (wanted && named.searching)) {
    return <SkelRows count={4} label="Loading" lines={1} meta flush className="es-rule-b" />
  }
  if (!permissions.can('resource:edit')) {
    return (
      <ListEmpty icon={Lock} title="Your role can't deploy">
        Deploying needs a role that can edit resources. Ask an admin of this workspace.
      </ListEmpty>
    )
  }
  if (wanted && !named.release) {
    return (
      <ListEmpty icon={Search} title="That deployment is not in this sandbox's history" action={<Button variant="outline" onClick={onCancel}>All deployments</Button>}>
        It may belong to another sandbox, or the application was unpublished and started again.
      </ListEmpty>
    )
  }

  const app = named.app
  const current = named.releases.find((release) => isCurrent(release, app))
  // A service keeps its type even when it is unpublished. A new sandbox
  // has no deployment revision, URL or history yet.
  const existingWorker = redesign && isWorkerApp(app)
  const hasService = existingWorker || !!app.url || !!app.active_release || !!app.pending_release ||
    app.published || named.releases.length > 0 || (app.worker !== undefined && app.revision > 0)
  if (!wanted && hasService && worker !== undefined && worker !== existingWorker) {
    return (
      <ListEmpty icon={Lock} title="This sandbox already has a service" action={<Button variant="outline" onClick={onCancel}>All deployments</Button>}>
        {existingWorker ? 'This sandbox is reserved for a private worker.' : 'This sandbox is reserved for a web service.'} Choose another sandbox to deploy a different service type.
      </ListEmpty>
    )
  }
  const initialWorker = redesign && (named.release ? isWorkerRelease(named.release, app) : worker ?? existingWorker)
  if (initialWorker && !capabilities.data.workers) {
    return (
      <ListEmpty icon={Lock} title="Workers are unavailable here" action={<Button variant="outline" onClick={onCancel}>All deployments</Button>}>
        This sandbox needs a gateway that supports private workers.
      </ListEmpty>
    )
  }
  if (databaseId && (!capabilities.data.appServices || rollbackId)) {
    return (
      <ListEmpty icon={Lock} title="This deployment can’t add a database link" action={<Button variant="outline" onClick={onCancel}>All deployments</Button>}>
        {rollbackId ? 'Rollback uses the latest saved variables. Link a database from Variables instead.' : 'Database links are unavailable in this instance.'}
      </ListEmpty>
    )
  }
  const common = {
    sandboxId,
    app,
    running: !!instance && isSandboxRunning(instance),
    session: instance?.sessionId,
    variablesEnabled: capabilities.data.variables,
    servicesEnabled: capabilities.data.appServices,
    onDone,
    onCancel,
  }
  if (named.release && (rollbackId || (initialWorker && isCurrent(named.release, app)))) {
    return (
      <RepeatForm
        {...common}
        key={JSON.stringify([sandboxId, wanted, rollbackId, databaseId, initialWorker])}
        release={named.release}
        worker={initialWorker}
        rollback={!!rollbackId}
        databaseId={databaseId}
      />
    )
  }
  return (
    <DeployForm
      {...common}
      key={JSON.stringify([sandboxId, fromId, initialWorker, databaseId, redesign])}
      // Redeploy starts from the named deployment; a new one from what is live.
      seed={named.release ?? current}
      redeploy={!!fromId}
      current={current}
      initialWorker={initialWorker}
      chooseService={redesign && capabilities.data.workers && !wanted && !hasService && worker === undefined}
      databaseId={databaseId}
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
  variablesEnabled: boolean
  servicesEnabled: boolean
  onDone: (releaseId: string | undefined) => void
  onCancel: () => void
}

function DeployForm({
  sandboxId,
  app,
  running,
  session,
  seed,
  redeploy,
  current,
  initialWorker,
  chooseService,
  databaseId,
  managedReleases,
  privateRepos,
  variablesEnabled,
  servicesEnabled,
  onDone,
  onCancel,
}: FormCommon & {
  seed: Release | undefined
  redeploy: boolean
  current: Release | undefined
  initialWorker: boolean
  chooseService: boolean
  databaseId?: string
  managedReleases: boolean
  privateRepos: boolean
}) {
  const redesign = useHostingRedesign()
  const seedKind = seed ? releaseKind(seed) : undefined
  const [selectedWorker, setWorker] = useState(initialWorker)
  const worker = redesign && selectedWorker
  // Only managed sources receive runtime variables. A port cannot replace a managed release.
  const managedActive = current && releaseKind(current) !== 'running_port'
  const portAllowed = !worker && !databaseId && !managedActive
  const choices = SOURCES.filter((source) => (source.id === 'port' ? portAllowed : managedReleases))
  // Start from the kind of the deployment being repeated; otherwise from a
  // repository, which is what a deployment usually is.
  const first: SourceKind =
    seedKind === 'workspace' ? 'workspace' : seedKind === 'running_port' && portAllowed ? 'port' : 'git'
  const [source, setSource] = useState<SourceKind>(choices.some((choice) => choice.id === first) ? first : (choices[0]?.id ?? 'port'))
  const [repo, setRepo] = useState(seedKind === 'github' ? (seed?.repo ?? '') : '')
  // The gateway asks for the paid plan whenever a clone carries an installation,
  // so a plan without private repositories redeploys without the earlier one.
  const seedInstallation = seedKind === 'github' ? (seed?.installation_id ?? 0) : 0
  const [installationId, setInstallationId] = useState(cloneInstallationId(seedInstallation, privateRepos))
  const [seededRepo] = useState(seedKind === 'github' ? (seed?.repo ?? '') : '')
  const [ref, setRef] = useState(seedKind === 'github' && seed?.ref && seed.ref !== 'HEAD' ? seed.ref : '')
  const [build, setBuild] = useState(seed?.build ?? '')
  const [start, setStart] = useState(seed?.start || 'npm start')
  const [port, setPort] = useState('')
  const [health, setHealth] = useState(seed?.health_path || app.health_path || '/')
  const [keep, setKeep] = useState(app.keep_running ?? false)
  // Redeploy starts from the replicas saved with that release; a new deployment from the ones serving now.
  const [pool, setPool] = useState<string[]>(() =>
    (redeploy && seed?.pool ? seed.pool : (app.targets?.map((target) => target.id) ?? [])).filter((id) => id !== sandboxId),
  )
  const [minimum, setMinimum] = useState(String(seed?.minimum || 1))
  const [rpm, setRpm] = useState(String(seed?.rpm || 600))
  const [confirmed, setConfirmed] = useState(false)
  const { instances } = useSandboxContext()
  const ports = useDetectedPorts(source === 'port' ? session : undefined)
  const managed = source !== 'port'
  const git = source === 'git'
  const showVariables = managed && variablesEnabled
  const variables = useAppVariables(sandboxId, showVariables, servicesEnabled, databaseId)
  const deploy = useReleaseSubmit(sandboxId, onDone, variables.verifyLinks)
  const conflict = showVariables && deploy.conflict
  // Dedicated sandboxes that can serve as replicas: not an agent's, not persistent, up or asleep.
  const peers = useMemo(
    () => instances.filter((item) => item.id !== sandboxId && !item.agentId && !item.persistent && ['running', 'sleeping'].includes(item.lifecycleState || item.status)),
    [instances, sandboxId],
  )
  const gone = pool.filter((id) => !peers.some((peer) => peer.id === id))
  const pick = (next: SourceKind) => {
    setSource(next)
    setConfirmed(false)
    if (!conflict) deploy.reset()
    if (next === 'port') variables.setEditor(null)
  }

  const blocked = blockedReason(app, running, redesign)
  const problem =
    (git && !repo.trim() && 'Choose a repository.') ||
    (managed && !start.trim() && 'Give a start command.') ||
    variables.problem ||
    (conflict && 'Review the latest variables.') ||
    (worker && !managed && 'Choose a GitHub repository or the workspace.') ||
    (!worker && portProblem(port, managed, app)) ||
    (!worker && !health.startsWith('/') && 'The health check path starts with /.') ||
    (!worker && !confirmed && 'Confirm that the address is public.') ||
    ''

  const submit = (event: { preventDefault: () => void }) => {
    event.preventDefault()
    if (blocked || problem) return
    const commands = {
      build: build.trim(),
      start: start.trim(),
      ...(git && {
        repo: repo.trim(),
        ref: ref.trim() || 'HEAD',
        ...(installationId > 0 && { installation_id: installationId }),
      }),
    }
    if (worker) {
      return void deploy.submit({ worker: true, public: false, keep_running: true, source: commands, variables: variables.patch })
    }
    const endpoint = {
      public: true as const,
      port: Number(port),
      health_path: health.trim(),
      keep_running: managed || keep,
    }
    if (!managed) return void deploy.submit(endpoint)
    void deploy.submit({
      ...endpoint,
      variables: variables.patch,
      source: {
        ...commands,
        ...(git && {
          pool,
          // Never more than there are machines: this sandbox and its replicas.
          minimum: Math.min(Math.max(1, Math.floor(Number(minimum)) || 1), pool.length + 1),
          rpm: Number(rpm) || 600,
        }),
      },
    })
  }

  const busy = deploy.isPending
  const workerDescription = redeploy && seedKind === 'github'
    ? 'Check out the selected Git ref again and start this private worker.'
    : 'Run a private background worker in this sandbox. Use a start command that keeps running.'
  const deployNote = worker
    ? 'The private worker stays running. Running compute is billed.'
    : git && pool.length > 0
      ? `Deploys to this sandbox and ${pool.length} ${pool.length === 1 ? 'replica' : 'replicas'}.`
      : 'Ready to deploy.'
  return (
    <form onSubmit={submit} className="flex min-h-0 flex-1 flex-col" noValidate>
      <Frame
        title={redeploy ? 'Redeploy' : 'New deployment'}
        sub={
          worker
            ? workerDescription + (app.published ? ' The old and new processes can run briefly at the same time.' : '')
            : redeploy && seed
              ? `The source and settings of ${shortSha(seed) || 'that deployment'}, ready to deploy again. The branch is checked out fresh, so it builds the newest commit.`
              : 'Build and start an application in this sandbox and publish it at a public address.'
        }
      >
        <fieldset disabled={busy} className="mt-6 min-w-0 space-y-7">
          {chooseService && (
            <Section title="Service type">
              <ChoiceGroup service choices={SERVICES} value={worker ? 'worker' : 'web'} onChange={(type) => {
                setWorker(type === 'worker')
                pick(type === 'worker' && source === 'port' ? 'git' : source)
              }} />
            </Section>
          )}
          <Section title="Source">
            <ChoiceGroup choices={choices} value={source} onChange={pick} />
            {!managedReleases && (
              <p className={cn('text-xs', META)}>
                Deploying from a repository or the workspace needs a Firecracker sandbox. This one can publish a port that is already listening.
              </p>
            )}
            {managedReleases && managedActive && !worker && (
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
                {seedInstallation > 0 && !privateRepos && repo === seededRepo && (
                  <p className={cn('text-xs', META)}>
                    The earlier deployment was cloned through your GitHub account. This plan clones without it, so this deploys only if the repository is public.
                  </p>
                )}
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
              {redesign && <div className="flex flex-wrap items-center gap-2 text-xs text-brand-main-300">
                <span>Fill in npm commands</span>
                {['JavaScript', 'TypeScript'].map((language) => {
                  const compiled = language === 'TypeScript'
                  const install = compiled ? 'npm ci && npm run build' : 'npm ci'
                  const command = `node ${compiled ? 'dist/' : ''}${worker ? 'worker' : 'server'}.js`
                  return (
                    <Button key={language} {...replayBlock} type="button" variant="outline" className="h-7 px-2 text-xs"
                      title={`${install} · ${command}`}
                      onClick={() => { setBuild(install); setStart(command) }}>
                      {language}
                    </Button>
                  )
                })}
              </div>}
              <Field label="Build command (optional)">
                <Input {...replayMask} value={build} onChange={(event) => setBuild(event.target.value)} maxLength={1024} placeholder="npm ci && npm run build" spellCheck={false} className={cn(FIELD, 'font-mono')} />
              </Field>
              <Field label="Start command" hint={`${worker ? '' : 'Your app listens on PORT. '}Commands are saved with the release, so keep secrets out of them.`}>
                <Input {...replayMask} value={start} onChange={(event) => setStart(event.target.value)} maxLength={512} spellCheck={false} className={cn(FIELD, 'font-mono')} />
              </Field>
            </Section>
          )}

          {showVariables && <VariableEditor form={variables} worker={worker} />}

          {!worker && (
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
          )}

          {!worker && git && (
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

          {!worker && (
            <Check checked={confirmed} onChange={setConfirmed} label="Anyone with the URL can reach this app">
              Anyone with the URL can reach this app.
            </Check>
          )}
        </fieldset>
        <FormFooter
          label="Deploy"
          busyLabel="Deploying"
          busy={busy}
          disabled={!!blocked || !!problem}
          error={deploy.error}
          onCancel={onCancel}
          note={blocked || problem || deployNote}
        >
          {conflict && <ReloadVariables form={variables} onReload={() => { setConfirmed(false); deploy.reset() }} />}
        </FormFooter>
      </Frame>
    </form>
  )
}

/** Rollback and redeploying the active worker both reuse the recorded source. */
function RepeatForm({ sandboxId, app, running, release, worker, rollback, databaseId, variablesEnabled, servicesEnabled, onDone, onCancel }: FormCommon & {
  release: Release
  worker: boolean
  rollback: boolean
  databaseId?: string
}) {
  const redesign = useHostingRedesign()
  const [port, setPort] = useState(release.port && release.port !== app.port ? String(release.port) : '')
  const [confirmed, setConfirmed] = useState(false)
  const variables = useAppVariables(sandboxId, variablesEnabled, servicesEnabled, databaseId)
  const deploy = useReleaseSubmit(sandboxId, onDone, variables.verifyLinks)
  const conflict = variablesEnabled && deploy.conflict
  const blocked = blockedReason(app, running, redesign)
  const problem = variables.problem || (conflict && 'Review the latest variables.') ||
    (!worker && portProblem(port, true, app)) || (!worker && !confirmed && 'Confirm that the address is public.') || ''
  const title = commitTitle(release)
  const source = releaseKind(release) === 'workspace' ? 'the current files in /workspace' : `the pinned commit ${shortSha(release)}`
  const label = rollback ? 'Roll back' : 'Redeploy'
  return (
    <form
      noValidate
      className="flex min-h-0 flex-1 flex-col"
      onSubmit={(event) => {
        event.preventDefault()
        if (blocked || problem) return
        if (!rollback) {
          return void deploy.submit({ worker: true, public: false, redeploy: release.id, variables: variables.patch })
        }
        void deploy.submit({
          rollback: release.id,
          ...repeatEndpoint(worker, port),
          variables: variables.patch && { version: variables.patch.version },
        })
      }}
    >
      <Frame title={label} sub={worker
        ? `Rebuild this private worker from ${source} with the original commands. The old and new processes can run briefly at the same time. Running compute is billed.`
        : 'Rebuild an earlier release from its pinned commit, with the commands and replicas it had. The current release keeps serving until this one is ready.'}>
        <fieldset disabled={deploy.isPending} className="mt-6 min-w-0 space-y-7">
          <Section title="Release">
            <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
              <Status name={redesign ? releaseStatus(release, app) : 'retired'} />
              <span className="font-mono text-sm font-medium text-brand-main-50">{shortSha(release) || (redesign && 'Workspace')}</span>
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
          {variablesEnabled && <VariableEditor form={variables} worker={worker} readOnly={rollback} />}
          {!worker && (
            <>
              <Section title="Endpoint">
                <Field label="Unused port" className="max-w-56" hint="The rebuilt release starts beside the current one, so it needs a port of its own.">
                  <Input type="number" inputMode="numeric" min={1024} max={65535} value={port} onChange={(event) => setPort(event.target.value)} placeholder={app.port === 3000 ? '3001' : '3000'} className={cn(FIELD, 'font-mono tabular-nums')} />
                </Field>
              </Section>
              <Check checked={confirmed} onChange={setConfirmed} label="Anyone with the URL can reach this app">
                Anyone with the URL can reach this app. <span className={META}>Running compute is billed.</span>
              </Check>
            </>
          )}
        </fieldset>
        <FormFooter
          label={rollback ? label : 'Deploy'}
          busyLabel={rollback ? 'Rolling back' : 'Deploying'}
          icon={rollback ? 'lucide:undo-2' : 'lucide:rotate-cw'}
          busy={deploy.isPending}
          disabled={!!blocked || !!problem}
          error={deploy.error}
          onCancel={onCancel}
          note={blocked || problem || (worker ? 'Deploys a private worker.' : `Rebuilds ${shortSha(release)}.`)}
        >
          {conflict && <ReloadVariables form={variables} onReload={() => { setConfirmed(false); deploy.reset() }} />}
        </FormFooter>
      </Frame>
    </form>
  )
}
