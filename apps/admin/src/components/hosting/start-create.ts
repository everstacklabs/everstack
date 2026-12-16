import { databaseCapacityNote, databaseVariable } from '@/components/deployments/sandbox/deployments/database-controls'
import { canRedeploy, repeatEndpoint, suggestPort } from '@/components/deployments/sandbox/deployments/release-model'
import { isSandboxRunning, sandboxPhase } from '@/components/deployments/sandbox/lifecycle'
import { getActiveOrgId } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { changeDatabase, DatabaseRejected, listDatabases, type DatabaseKind } from '@/server/app-services'
import {
  createProject, placeResource, ProjectError, readProduction,
  type Environment, type Project, type Resource,
} from '@/server/hosting-projects'
import { createSandbox, getSandboxInstance, SandboxRPCError, type CreateSandboxParams } from '@/server/sandbox'
import {
  sandboxApp, sandboxAppCapabilities, SandboxAppError, sandboxAppVariables, type AppCapabilities, type AppVariableInput, type ReleaseAction,
} from '@/server/sandbox-app'
import { resourceId } from './hosting-search'
import { containsResource, placement } from './project-model'
import type { Repository } from './start-options'

type Connection = { id: string; name: string; release: string; worker: boolean }
type Source = { repo: Repository; branch: string; build: string; start: string; port: number; entries: AppVariableInput[] }
export type StartPlan = {
  name: string
  machine?: CreateSandboxParams
  source?: Source
  database?: { id?: string; name: string; kind: DatabaseKind }
  connect: Connection[]
}

// In the open dialog only. Keep a receipt after each successful write so a
// placement review, timeout or second database link never repeats earlier work.
export function newProgress(environment?: Environment) {
  return {
    project: environment?.project,
    taken: new Set(environment?.components.map((item) => item.slug)),
    requestId: crypto.randomUUID(),
    machine: undefined as string | undefined,
    pendingMachine: undefined as CreateSandboxParams | undefined,
    store: undefined as string | undefined,
    placed: new Set<string>(),
    releases: new Map<string, string>(),
    reviewFor: undefined as string | undefined,
    manual: false,
    changed: false,
  }
}

export type Progress = ReturnType<typeof newProgress>
const resourceKey = (row: Resource) => row.kind + '/' + row.id
const validId = (id: unknown): id is string => typeof id === 'string' && resourceId(id)

export function sourceProblem(caps: AppCapabilities, source: Source, database: boolean) {
  if (!caps.enabled || !caps.managedReleases) return 'GitHub releases are unavailable on this machine.'
  if (source.repo.private && !caps.privateRepoDeploy) return 'This instance cannot deploy private repositories.'
  if (database && !caps.appServices) return 'This machine cannot connect to managed databases.'
  if (source.entries.length && !caps.variables) return 'This machine does not support runtime variables.'
  return ''
}

async function wait(signal: AbortSignal) {
  signal.throwIfAborted()
  await new Promise<void>((resolve, reject) => {
    const timer = window.setTimeout(() => {
      signal.removeEventListener('abort', cancel)
      resolve()
    }, 2500)
    function cancel() {
      window.clearTimeout(timer)
      reject(signal.reason)
    }
    signal.addEventListener('abort', cancel, { once: true })
  })
}

async function connectionSettings(app: Connection, kind: DatabaseKind, signal: AbortSignal) {
  const [caps, status, variables] = await Promise.all([
    sandboxAppCapabilities(app.id, signal), sandboxApp(app.id, undefined, signal), sandboxAppVariables(app.id, signal),
  ])
  const release = status.history?.find((item) => item.id === app.release)
  if (!caps.appServices || (app.worker && !caps.workers) || !status.published || status.pending_release || status.active_release !== app.release ||
    !release || !canRedeploy(release) || !!status.worker !== app.worker) {
    throw new ProjectError('Check the current deployment for ' + app.name + ' before connecting it.')
  }
  const name = databaseVariable(kind)
  if (variables.variables.some((row) => row.name === name)) {
    throw new ProjectError(name + ' is already in use on ' + app.name + '. No variables were replaced.')
  }
  if (variables.variables.length >= 64) throw new ProjectError('The variable limit has been reached on ' + app.name + '.')
  return { name, version: variables.version, endpoint: repeatEndpoint(app.worker, suggestPort(status.port ?? 0, [])) }
}

export async function startResources(
  plan: StartPlan, progress: Progress, scope: readonly [string, string | null, string | undefined],
  signal: AbortSignal, report: (message: string, waiting?: boolean) => void, fingerprint?: string,
): Promise<Project> {
  const { name, source, database, connect, machine } = plan
  const check = () => {
    signal.throwIfAborted()
    if (scope[0] !== getApiBaseUrl() || scope[1] !== getActiveOrgId()) {
      throw new ProjectError('The current instance changed. Open the project again.', 'denied')
    }
  }
  const timed = () => {
    check()
    return AbortSignal.any([signal, AbortSignal.timeout(30_000)])
  }
  async function place(row: Resource) {
    const key = resourceKey(row)
    if (progress.placed.has(key)) return
    const project = progress.project!
    const input = placement(row, progress.taken)
    report('Adding ' + row.name + ' to Production…')
    const consent = progress.reviewFor === key ? fingerprint : undefined
    progress.reviewFor = undefined
    try {
      check()
      const result = await placeResource(project, input, signal, consent)
      progress.project = { ...project, revision: result.revision }
      progress.taken.add(input.slug)
      progress.placed.add(key)
    } catch (error) {
      if (error instanceof ProjectError && error.review) progress.reviewFor = key
      if (!(error instanceof ProjectError) || error.reason === 'changed' || error.reason === 'unknown') {
        progress.changed = true
        throw new ProjectError('Check the latest project before continuing. Resources already created will be kept.', 'changed')
      }
      throw error
    }
  }
  async function deploy(id: string, action: ReleaseAction) {
    if (progress.releases.has(id)) return
    // Provisioning can take minutes. An app or its database may have
    // left this project, or the underlying machine may have been replaced.
    const project = progress.project!
    const latest = await readProduction(project.slug, timed())
    const target = latest.components.find((item) => item.sandbox_id === id && item.placement === 'placed')
    if (latest.truncated || latest.project.id !== project.id || latest.id !== project.production_id ||
      latest.project.revision !== project.revision || !target ||
      (source && (target.kind !== 'sandbox' || target.app)) ||
      (database && !latest.components.some((item) => item.placement === 'placed' &&
        item.service_id === progress.store && item.kind === database.kind && item.database_status === 'ready'))) {
      progress.manual = true
      throw new ProjectError('Production changed. Review its current apps and databases before deploying.')
    }
    // There is no idempotency key for a release. Do not issue a second
    // deployment when the server might have accepted the first one.
    progress.manual = true
    const status = await sandboxApp(id, action, timed()).catch((error: unknown) => {
      if (error instanceof SandboxAppError && error.status >= 400 && error.status < 500) {
        progress.manual = false
        if (error.status === 403 || error.status === 401) throw new ProjectError('You don’t have permission to deploy with these settings.', 'denied')
        if (error.status === 409 || error.status === 412) throw new ProjectError('Check the latest deployment and variables before deploying.')
        if (error.status === 429) throw new ProjectError('Deployment capacity reached. Try again later.')
        throw new ProjectError('The deployment was rejected. Check the source, commands and variable settings.')
      }
      throw error
    })
    const previous = 'redeploy' in action ? action.redeploy : undefined
    const release = status.pending_release || (status.active_release !== previous ? status.active_release : undefined) ||
      status.history?.find((item) => ['queued', 'building'].includes(item.state))?.id
    if (!release || !validId(release)) throw new ProjectError('Check Deployments to see whether the release was accepted.')
    progress.releases.set(id, release)
    progress.manual = false
  }

  check()
  const retry = progress.pendingMachine
  if (progress.changed || (progress.manual && (!retry || !machine || retry.name !== name))) {
    throw new ProjectError('Check the project before continuing.')
  }
  if (database && !progress.store) {
    report('Checking database access…')
    const catalog = await listDatabases(timed())
    if ((source || connect.length) && !catalog.can_link) throw new ProjectError('You cannot connect a database here.')
    if (!database.id) {
      if (!catalog.can_provision) throw new ProjectError('You cannot create databases here.')
      const capacity = databaseCapacityNote(catalog)
      if (capacity) throw new ProjectError(capacity)
      if (catalog.services.some((row) => row.name === database.name)) throw new ProjectError('That database name is already in use.')
    } else if (!catalog.services.some((row) => row.id === database.id && row.kind === database.kind && row.status === 'ready')) {
      throw new ProjectError('The selected database is no longer ready.')
    }
    for (const app of connect) await connectionSettings(app, database.kind, timed())
  }
  if (!progress.project) {
    check()
    report('Creating project…')
    progress.manual = true
    try {
      progress.project = await createProject(name, signal)
      progress.manual = false
    } catch (error) {
      if (error instanceof ProjectError && error.reason !== 'unknown') progress.manual = false
      throw error
    }
  }
  if (machine) {
    if (!progress.machine) {
      report('Starting the sandbox…')
      const attempt = timed()
      // The gateway fingerprints the entire request. Only this exact payload
      // can recover a sandbox after a lost acknowledgement.
      progress.pendingMachine = retry ?? { ...machine, requestId: progress.requestId }
      progress.manual = true
      const uncertain = new ProjectError('A sandbox may already exist.', 'unknown')
      const created = await createSandbox(progress.pendingMachine, attempt).catch((error: unknown) => {
        // A conflict can mean a sandbox already exists. Even a definite
        // rejection of a retry says nothing about the original attempt.
        if (retry || !(error instanceof SandboxRPCError) || error.status < 400 || error.status >= 500 ||
          [408, 409, 499].includes(error.status)) throw uncertain
        progress.manual = false
        progress.pendingMachine = undefined
        if (error.status === 401 || error.status === 403) throw new ProjectError('You don’t have permission to create a sandbox.', 'denied')
        if (error.status === 429) throw new ProjectError('Sandbox capacity reached. Try again later.')
        throw new ProjectError('The sandbox request was rejected. Check the name, image and size.')
      })
      if (!validId(created?.id)) throw uncertain
      progress.machine = created.id
      progress.pendingMachine = undefined
      progress.manual = false
    }
    const id = progress.machine
    const row: Resource = { kind: 'sandbox', name, id, status: 'running' }
    if (!progress.placed.has(resourceKey(row))) {
      report('Waiting for the sandbox to start…', true)
      for (let attempt = 0; ; attempt++) {
        const instance = await getSandboxInstance(scope[1] ?? '', id, timed())
        if (instance.id !== id) throw new ProjectError('Couldn’t verify the new sandbox.')
        if (isSandboxRunning(instance)) break
        if (!['starting', 'unknown'].includes(sandboxPhase(instance))) {
          throw new ProjectError('The sandbox didn’t start. Check its status before continuing.')
        }
        if (attempt >= 48) throw new ProjectError('The sandbox is still starting. Check again shortly.')
        await wait(signal)
      }
      // Pending deployments cannot be placed. Place the clean machine
      // before deploying. The environment reclassifies it as an app.
      await place(row)
    }
    if (source) {
      report('Checking application hosting…')
      const problem = sourceProblem(await sandboxAppCapabilities(id, timed()), source, !!database)
      if (problem) throw new ProjectError(problem)
    }
  }
  if (database) {
    if (!progress.store) {
      if (database.id) progress.store = database.id
      else {
        report('Creating the database…')
        progress.manual = true
        const created = await changeDatabase({ action: 'create', kind: database.kind, name: database.name, signal: timed() })
          .catch((error: unknown) => {
            if (!(error instanceof DatabaseRejected)) throw error
            progress.manual = false
            throw new ProjectError(error.message, error.status === 403 ? 'denied' : undefined)
          })
        if (!created || !validId(created.id) || created.kind !== database.kind || created.name !== database.name) {
          throw new ProjectError('Check Databases to find the new service before continuing.')
        }
        progress.store = created.id
        progress.manual = false
      }
    }
    const id = progress.store
    if (!database.id) await place({ kind: database.kind, name: database.name, id, status: 'provisioning' })
    if (source || connect.length) {
      report('Waiting for ' + database.name + ' to accept connections…', true)
      for (let attempt = 0; ; attempt++) {
        const catalog = await listDatabases(timed())
        const row = catalog.services.find((item) => item.id === id && item.kind === database.kind)
        if (!catalog.can_link || !row) throw new ProjectError('The database is unavailable. Review access before connecting.')
        if (row.status === 'ready') break
        if (row.status !== 'provisioning') throw new ProjectError('The database needs attention. Check its status before continuing.')
        if (attempt >= 48) throw new ProjectError('The database is still provisioning. Check again shortly.')
        await wait(signal)
      }
    }
    for (const app of connect) {
      if (progress.releases.has(app.id)) continue
      report('Connecting ' + app.name + '…')
      const settings = await connectionSettings(app, database.kind, timed())
      await deploy(app.id, {
        ...settings.endpoint, redeploy: app.release,
        variables: { version: settings.version, set: [{ name: settings.name, secret: true, service_id: id }] },
      })
    }
  }
  if (source && progress.machine) {
    const { repo, build, start, port, branch } = source
    const set = [...source.entries]
    if (database && progress.store) set.push({ name: databaseVariable(database.kind), secret: true, service_id: progress.store })
    report('Submitting the release…')
    await deploy(progress.machine, {
      public: true, keep_running: true, port, health_path: '/',
      source: { repo: repo.fullName, ref: branch, build, start, ...(repo.private && { installation_id: repo.installationId }) },
      ...(set.length && { variables: { version: '', set } }),
    })
  }
  check()
  return progress.project
}

export async function reconcileProgress(progress: Progress, plan: StartPlan, signal: AbortSignal) {
  const project = progress.project
  if (!project) return
  const latest = await readProduction(project.slug, signal)
  if (latest.project.id !== project.id || latest.id !== project.production_id || latest.truncated) {
    throw new ProjectError('Couldn’t verify this project. Return to Projects.', 'missing')
  }
  const machine = progress.machine && containsResource(latest, { id: progress.machine, kind: 'sandbox' })
  const store = progress.store && plan.database && containsResource(latest, { id: progress.store, kind: plan.database.kind })
  if ((!machine && progress.placed.has('sandbox/' + progress.machine)) ||
    (!store && (plan.database?.id || progress.placed.has(plan.database?.kind + '/' + progress.store)))) {
    progress.manual = true
    throw new ProjectError('A resource left this project. Review Production before continuing.')
  }
  progress.project = latest.project
  progress.taken = new Set(latest.components.map((item) => item.slug))
  progress.placed.clear()
  if (machine) progress.placed.add('sandbox/' + progress.machine)
  if (store) progress.placed.add(plan.database!.kind + '/' + progress.store)
  progress.reviewFor = undefined
  progress.changed = false
}
