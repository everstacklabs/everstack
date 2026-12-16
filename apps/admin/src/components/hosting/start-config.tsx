import { useLayoutEffect, useMemo, useState } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@everstack/ui/components'
import { DatabaseLogo, databaseCapacityNote, databaseVariable } from '@/components/deployments/sandbox/deployments/database-controls'
import { parseEnv, variablePlan } from '@/components/deployments/sandbox/deployments/variable-model'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { databasesEnabled, listDatabases } from '@/server/app-services'
import type { Environment } from '@/server/hosting-projects'
import { listSandboxCatalog, readSandboxMachines } from '@/server/sandbox'
import { sandboxAppCapabilities } from '@/server/sandbox-app'
import { HostingEstimate, legacyDatabaseItem, machineItem, useHostingPrices } from './hosting-prices'
import { ReviewList } from './project-forms'
import { isDatabase, kinds, projectMap, validName } from './project-model'
import { newProgress, reconcileProgress, sourceProblem, startResources, type StartPlan } from './start-create'
import { DatabaseFields, MachineLine, NameFields, SourceFields, Variables } from './start-fields'
import { usePastedRepository } from './start-github'
import type { StartPage } from './start-options'
import { useProjectChange, useUnplaced } from './use-projects'

type ConfigPage = Extract<StartPage, { kind: 'configure' | 'provision' | 'sandbox' }>
const options = { retry: false, gcTime: 0, staleTime: 30_000, refetchOnWindowFocus: false } as const

export function useStartDatabases(enabled: boolean) {
  const key = useHostingKey()
  return useQuery({
    ...options, queryKey: ['hosting-start-databases', ...key], enabled,
    queryFn: async ({ signal }) => await databasesEnabled(signal) ? listDatabases(signal) : null,
  })
}

function useCatalogs(page: ConfigPage, environment?: Environment) {
  const key = useHostingKey()
  const machines = useQuery({
    ...options, queryKey: ['hosting-start-machines', ...key], enabled: page.kind !== 'provision',
    queryFn: async ({ signal }) => {
      const [catalog, profiles] = await Promise.all([listSandboxCatalog(signal), readSandboxMachines(signal)])
      return { templates: catalog.templates.map(({ id, name, slug }) => ({ id, name, slug })), ...profiles }
    },
  })
  const databases = useStartDatabases(page.kind !== 'sandbox')
  const current = environment?.components.find((row) => row.placement === 'placed' && row.sandbox_id)?.sandbox_id
  const inventory = useUnplaced(page.kind === 'configure' && !current)
  const sample = current ?? inventory.data?.resources.find((row) => !isDatabase(row) && row.status === 'running')?.id
  // The capabilities endpoint takes a real machine id. On first run the
  // authoritative check must wait until the new machine is available.
  const support = useQuery({
    ...options, queryKey: ['hosting-start-support', ...key, sample], enabled: page.kind === 'configure' && !!sample,
    queryFn: ({ signal }) => sandboxAppCapabilities(sample!, signal),
  })
  return { machines, databases, support }
}

const bytes = (text: string) => new TextEncoder().encode(text).length
const databaseName = /^[a-z][a-z0-9-]{0,46}[a-z0-9]$/

export function startProblem({ name, database, source, machine }: StartPlan) {
  if (!validName(name)) return 'Choose a name of up to 96 bytes without control characters.'
  if (machine && /^(?:fn-|sbx_|wks_)/i.test(name)) return 'Use a name that doesn’t start with fn-, sbx_ or wks_.'
  if (database && !database.id && !databaseName.test(database.name)) {
    return 'Database names need 2 to 48 lowercase letters, digits or hyphens. Start with a letter and end with a letter or digit.'
  }
  if (!source) return ''
  const { branch, start, build, port, entries, repo } = source
  if (!/^[a-z0-9][\w./-]{0,150}$/i.test(branch) || branch.includes('..')) return 'Enter a valid branch, tag or commit.'
  if (repo.private && !repo.installationId) return 'Connect GitHub to deploy a private repository.'
  if (!start || /[\r\n\0]/.test(start) || bytes(start) > 512) return 'Enter a single-line start command of up to 512 bytes.'
  if (/[\r\n\0]/.test(build) || bytes(build) > 1024) return 'Use a single-line build command of up to 1,024 bytes.'
  if (!Number.isInteger(port) || port < 1024 || port > 65535 || port === 8080) return 'Choose a port from 1024 to 65535, except 8080.'
  const changes = new Map(entries.map((row) => [row.name, row]))
  if (database) {
    const key = databaseVariable(database.kind)
    if (changes.has(key)) return 'Remove the duplicate ' + key + ' before connecting this database.'
    changes.set(key, { name: key, secret: true, service_id: database.id ?? 'new' })
  }
  return variablePlan({ version: '', variables: [] }, changes).problem
}

export function StartConfig({ page, environment, onBusy, onClose }: {
  page: ConfigPage; environment?: Environment; onBusy: (busy: boolean) => void; onClose: () => void
}) {
  const scope = useHostingKey()
  const client = useQueryClient()
  const navigate = useNavigate()
  const { run, error, busy, refresh, clear } = useProjectChange()
  const { machines, databases, support } = useCatalogs(page, environment)
  const engine = page.kind === 'provision' ? page.engine : undefined
  const { repo, resolving } = usePastedRepository(page.kind === 'configure' ? page.repo : undefined)
  const [snapshot] = useState(environment)
  const model = useMemo(() => snapshot && projectMap(snapshot), [snapshot])
  const [draftName, setName] = useState(() => repo?.fullName.split('/').pop() ??
    (engine ? (snapshot?.project.slug || 'project') + (engine === 'postgres' ? '-db' : '-cache') : 'dev-box'))
  const [start, setStart] = useState('')
  const [build, setBuild] = useState('')
  const [port, setPort] = useState('3000')
  const [ref, setRef] = useState<string>()
  const branch = ref ?? (repo?.branch || 'HEAD')
  const [env, setEnv] = useState('')
  const [selection, select] = useState(page.kind === 'configure' && page.database || '')
  const [apps, chooseApps] = useState(new Set<string>())
  const [templateId, setTemplate] = useState<string>()
  const [sizeId, chooseSize] = useState<string>()
  const [progress] = useState(() => newProgress(snapshot))
  const [saved, setSaved] = useState<StartPlan>()
  const name = saved?.name ?? draftName
  const [status, setStatus] = useState({ message: '', waiting: false })
  const report = (message: string, waiting = false) => setStatus({ message, waiting })
  const [confirmed, setConfirmed] = useState(false)
  useLayoutEffect(() => { onBusy(busy) }, [busy, onBusy])
  useLayoutEffect(() => () => onBusy(false), [onBusy])

  const prices = useHostingPrices()
  const catalog = databases.data
  const capacity = catalog && databaseCapacityNote(catalog)
  const profiles = machines.data
  const defaultSlug = repo ? (repo.language?.toLowerCase() === 'python' ? 'python' : 'node') : 'ubuntu'
  const template = profiles?.templates.find((item) => templateId ? item.id === templateId : item.slug === defaultSlug) ??
    profiles?.templates[0]
  const size = profiles?.sizes.find((option) => option.id === sizeId) ?? profiles?.sizes[0]
  const parsed = env.trim() ? parseEnv(env) : { entries: [] }
  const chosen = model?.map.databases.find((db) => db.id === selection)
  const serviceName = name.trim()
  const database = engine ? { name: serviceName, kind: engine } : selection === 'new'
    ? { name: serviceName.toLowerCase().replace(/[^a-z0-9-]+/g, '-') + '-db', kind: 'postgres' as const }
    : chosen && { id: chosen.id, name: chosen.name, kind: chosen.kind }
  const connect = model?.map.apps.flatMap((app) => apps.has(app.id) && app.releaseId
    ? [{ id: app.id, name: app.name, release: app.releaseId, worker: app.worker }] : []) ?? []
  const plan: StartPlan = saved ?? {
    name: serviceName, database, connect,
    machine: template && !engine ? {
      name: serviceName, templateId: template.id, networkMode: 'allow',
      ...(size && { machineClass: profiles?.machineClass, cpuLimit: size.cpu, memoryMb: size.memoryMb, diskMb: size.diskMb || undefined }),
    } : undefined,
    source: repo && { repo, branch, build: build.trim(), start: start.trim(), port: Number(port), entries: parsed.entries ?? [] },
  }
  // Quotes are only for the draft. Once provisioning starts, retries
  // resume the saved plan and may already have created some resources.
  const book = saved ? null : prices
  const compute = !engine && machines.isSuccess && machineItem('machine', profiles?.machineClass, size)
  const store = database && databases.isSuccess && catalog &&
    legacyDatabaseItem('database', database.kind, catalog.storage_gib, 'id' in database)
  const requiresStore = !!database || !!selection
  const waiting = resolving || (!engine && machines.isPending) || (requiresStore && databases.isPending) || (!!repo && support.isFetching)
  const supportProblem = plan.source && support.data && !support.data.missing ? sourceProblem(support.data, plan.source, !!database) : ''
  const setupProblem = snapshot?.truncated ? 'The project is incomplete. Reload Production before adding services.'
    : !engine && machines.isError ? 'Couldn’t load the sandbox catalog.'
    : !engine && !template ? 'No sandbox images are available.'
    : requiresStore && databases.isError ? 'Couldn’t check database availability.'
    : requiresStore && !catalog ? 'Managed databases are unavailable on this instance.'
    : requiresStore && !database ? 'The selected database is no longer in this project.'
    : database && !('id' in database) && !catalog?.can_provision ? 'You cannot create databases here.'
    : database && !('id' in database) && capacity ? capacity
    : database && !('id' in database) && catalog?.services.some((item) => item.name === database.name) ? 'That database name is already in use.'
    : requiresStore && (repo || connect.length) && !catalog?.can_link ? 'You cannot connect a database here.'
    : supportProblem || parsed.error || startProblem(plan)
  const retryMachine = !!progress.pendingMachine
  const needsReview = progress.manual && !retryMachine
  const disabled = busy || needsReview || (!saved && (waiting || !!setupProblem))
  const machineImage = <div className="start-label">
    <span>Machine image</span>
    <Select value={template?.id ?? ''} disabled={busy || !!saved || !profiles?.templates.length}
      onValueChange={(id) => { setTemplate(id); clear() }}>
      <SelectTrigger aria-label="Machine image" className="project-field">
        <SelectValue placeholder={machines.isPending ? 'Loading images…' : 'No images available'} />
      </SelectTrigger>
      <SelectContent align="start" className="project-menu start-images">
        {profiles?.templates.map((item) => <SelectItem key={item.id} value={item.id}>{item.name}</SelectItem>)}
      </SelectContent>
    </Select>
    <span className="start-meta">Outbound access allowed</span>
  </div>
  const button = retryMachine ? 'Retry same request' : error?.review ? 'Confirm and add'
    : progress.changed ? 'Reload project' : saved ? 'Continue' : repo ? 'Deploy' : !engine ? 'Create sandbox'
    : connect.length ? 'Create and connect to ' + connect.length + (connect.length === 1 ? ' app' : ' apps') : 'Create database'
  const invalidate = () => {
    refresh(progress.project?.slug)
    if (progress.store) void client.invalidateQueries({ queryKey: ['app-databases', scope[0], scope[1]] })
    for (const id of progress.releases.keys()) {
      void client.invalidateQueries({ queryKey: ['sandbox-app', scope[0], scope[1], id] })
    }
  }
  function submit() {
    if (disabled) return
    void run(async (signal) => {
      if (progress.changed) {
        await reconcileProgress(progress, plan, signal)
        report('Project refreshed. Review the selection before continuing.')
        return
      }
      setConfirmed(!!error?.review)
      setSaved(plan)
      try {
        const project = await startResources(plan, progress, scope, signal, report, error?.review?.fingerprint)
        if (signal.aborted) return
        const release = [...progress.releases.entries()][0]
        onClose()
        if (!snapshot || release) {
          void navigate({
            to: '/hosting/$project/production', params: { project: project.slug }, replace: !!snapshot,
            state: release ? { hostingBuild: { project: project.id, scope: JSON.stringify(scope), machine: release[0], id: release[1] } } : {},
          })
        }
      } finally {
        if (!signal.aborted) {
          if (!progress.manual && !progress.machine && !progress.store && !(progress.project && !snapshot)) setSaved(undefined)
          invalidate()
        }
      }
    })
  }

  return (
    <form className="start-config" onSubmit={(event) => { event.preventDefault(); if (!error?.review) submit() }}>
      <fieldset className="start-fields" disabled={busy || !!saved} onChange={saved ? undefined : clear}>
        {repo && <SourceFields repo={repo} branch={branch} setBranch={setRef} build={build} setBuild={setBuild}
          start={start} setStart={setStart} port={port} setPort={setPort} />}
        {repo && <Variables value={env} onChange={setEnv} map={model} selection={selection} select={select}
          canLink={!!catalog?.can_link} canAdd={!!catalog?.can_provision && catalog.can_link && !capacity} />}
        {engine && <DatabaseFields engine={engine} map={model} selected={apps} onSelect={chooseApps} allowed={!!catalog?.can_link} />}
        {page.kind === 'sandbox' && <section className="start-section">
          <h3>Sandbox</h3>
          {machineImage}
        </section>}
        <NameFields name={name} onName={setName} inside={!!snapshot} app={!!repo} />
      </fieldset>
      <div className="start-summary">
        <fieldset disabled={busy || !!saved} className="min-w-0" onChange={saved ? undefined : clear}>
          <h3>What gets created</h3>
          {!engine && <MachineLine name={name} template={template} sizes={profiles?.sizes || []} size={size} choose={chooseSize}
            book={machines.isSuccess ? book : null} machineClass={profiles?.machineClass} hasTotal={!!store && !store.existing} />}
          {database && <div className="start-summary-line">
            <DatabaseLogo kind={database.kind} className="size-5 shrink-0" />
            <span className="min-w-0 flex-1">
              <span className="truncate">{database.name}</span>
              <span className="start-meta">{'id' in database ? 'Existing ' : ''}{kinds[database.kind]}
                {catalog?.storage_gib ? ' · ' + catalog.storage_gib + ' GiB storage' : ''}</span>
            </span>
          </div>}
          {book && store && <div className="mt-2">
            <HostingEstimate book={book} items={[store]} variant={compute ? 'compact' : 'detail'} />
          </div>}
          {book && compute && store && !store.existing && <div className="mt-3 border-t border-[var(--es-edge)] pt-3" aria-live="polite">
            <HostingEstimate book={book} title="Total for new resources" items={[compute, store]} />
          </div>}
          {repo && <div className="mt-4">{machineImage}</div>}
        </fieldset>
        <p className="start-meta">{snapshot ? 'Adding to ' + snapshot.project.name + ' in Production.' : 'Every project starts with Production.'}
          {' '}{repo ? 'The deployed app will have a public address.' : 'Only owners and admins can change Production.'}</p>
        <div className="start-confirm">
          {saved && <div className="grid gap-1 text-xs">
            {progress.project && <p>Project · {progress.project.name}</p>}
            {progress.machine && <p>Sandbox · {progress.machine}</p>}
            {progress.store && <p>Database · {progress.store}</p>}
            {[...progress.releases.values()].map((id) => <p key={id}>Release · {id}</p>)}
          </div>}
          {error?.review ? <ReviewList review={error.review} changed={confirmed} /> :
            error ? <p role="alert" className="text-danger">
              {error.message}
              {retryMachine && <> Check <Link to="/hosting" hash="unplaced" target="_blank" rel="noreferrer"
                className="underline">Not in a project</Link> before retrying.</>}
            </p> :
            busy || saved || waiting ? <p role="status">{status.message || 'Checking available resources…'}</p> :
            setupProblem && <p className="start-meta">{setupProblem}</p>}
          {!busy && (machines.isError || databases.isError) && !saved &&
            <button className="start-quiet" type="button" onClick={() => {
              if (machines.isError) void machines.refetch()
              if (databases.isError) void databases.refetch()
            }}>Check again</button>}
          {needsReview && !busy ? <button type="button" className="hosting-control" onClick={onClose}>Close and check resources</button> :
            <button type="button" className="hosting-control start-primary" disabled={disabled} onClick={submit}>{busy ? 'Working…' : button}</button>}
          {busy && status.waiting && <>
            <button type="button" className="start-quiet" onClick={() => {
              invalidate()
              onClose()
            }}>Stop waiting</button>
            <span className="start-meta">Created resources will be kept. Remaining steps will stop.</span>
          </>}
          {!busy && !error && !setupProblem && <span className="start-meta">
            {repo ? 'Follow the build on Overview.' : connect.length ? 'Selected apps will restart.' : 'Check progress on Overview.'}
          </span>}
        </div>
      </div>
    </form>
  )
}
