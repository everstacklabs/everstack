import { Link, useLocation, useNavigate } from '@tanstack/react-router'
import { useState } from 'react'
import { ui } from '@everstack/ui'
import { Ellipsis, Globe, Lock, RotateCw } from 'lucide-react'
import { DeploymentNew } from '@/components/deployments/sandbox/deployments/deployment-new'
import { blockedReason, canRedeploy, isCurrent } from '@/components/deployments/sandbox/deployments/release-model'
import { DatabaseAccess } from '@/components/deployments/sandbox/deployments/use-app-variables'
import { useDeployCapabilities, useDeployment } from '@/components/deployments/sandbox/deployments/use-deployments'
import { isSandboxRunning, sandboxPhase } from '@/components/deployments/sandbox/lifecycle'
import { SandboxProvider } from '@/components/deployments/sandbox/sandbox-context'
import { networkRule, sandboxNetworkMode } from '@/components/deployments/sandbox/sandbox-model'
import { hostingSection } from '@/components/layout/shell/hosting-targets'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { useSandboxInstance } from '@/hooks/deployments/use-sandbox'
import { GitHubPickerScope } from '@/hooks/integrations/use-github'
import { replayBlock, replayMask } from '@/lib/replay-privacy'
import { publicAddress } from '@/lib/hosting-address'
import { SandboxAppError } from '@/server/sandbox-app'
import { AppAssets, AppMark } from './app-card'
import { type AppDetail, type Change, releaseNumber } from './app-detail'
import { AppHome, AppSettings, Domains, Variables } from './app-panels'
import { AppLogs, Load } from './app-output'
import { DetailHeading, DetailLoading, DetailMessage, DetailTabs, Retry, StateDot } from './detail-parts'
import { resourceId, type AppSearch } from './hosting-search'
import { HostingRelease, ReleaseList } from './hosting-release'
import { useDetailProject, usePublishDetail, type ProjectService } from './project-navigation'
import { ProjectAppSettings } from './service-settings'
import { ServiceFrame, LockedTab, ownerOnly, ReadOnlyBar } from './service-frame'
import { ServiceShell } from './service-shell'
import { hostingInfo } from './map-facts'
import { appSnapshot, buildMap } from './map-model'
import { useHostingMap } from './use-hosting-map'
import { useRefreshProduction } from './use-projects'

const { Dialog, DialogTitle, DialogContent, DialogDescription, DropdownMenu, DropdownMenuTrigger,
  DropdownMenuContent, DropdownMenuItem } = ui

type Props = { sandboxId: string; releaseId?: string; search?: AppSearch }

export function HostingApp({ sandboxId, releaseId, search = {} }: Props) {
  const project = useDetailProject('app', sandboxId)
  const service = project?.service
  const data = useHostingMap(0, { appId: sandboxId, project: project?.info, readOnly: !!project && !service?.caps.production })
  const [, org] = useHostingKey()
  const { scope, access } = data
  const valid = resourceId(sandboxId) && (releaseId === undefined || resourceId(releaseId))
  const id = valid && access.sandboxes ? sandboxId : ''
  const machine = useSandboxInstance(id || undefined, { fresh: true })
  const capability = useDeployCapabilities(id, { watch: true })
  const mismatch = !!(org && machine.data?.tenantId && machine.data.tenantId !== org)
  const enabled = id && !mismatch && machine.isSuccess && capability.isSuccess && capability.data.enabled
  const history = useDeployment(enabled ? id : '', enabled ? releaseId ?? '' : '', { verify: true })
  const { app, release } = history
  const instance = machine.data
  const missing = mismatch || capability.data?.missing || (instance && (sandboxPhase(instance) === 'deleted' || instance.id !== id)) ||
    (machine.error && /\b404\b|not_found/i.test(machine.error.message)) ||
    (history.error instanceof SandboxAppError && history.error.status === 404)
  const snapshot = enabled && instance && app && history.verified && !history.error && !missing
    ? buildMap([{ sandbox: instance, app: appSnapshot(app) }], data.map.databases, []).apps[0] : undefined
  const hash = useLocation({ select: (location) => location.hash })
  const tab = service && (releaseId || (!search.tab && hash === 'releases')) ? 'releases' : search.tab
  const active = hostingSection(tab, hash, releaseId)
  const node = service && snapshot ? { ...snapshot, name: service.item.name } : snapshot
  const info = hostingInfo(data, node)
  if (node && scope.editApp(id) && capability.data?.variables && (!node.worker || capability.data.workers)) {
    info.variables.unshift({ id, name: node.name })
  }
  const palette = usePublishDetail({
    ...info, active,
    crumb: !service && releaseId && release && node ? 'release ' + releaseNumber(release.id) : node?.name,
    crumbMark: service && node && <AppMark app={node} className="size-4" />,
    parent: !service && releaseId && release && node ? { id, name: node.name } : undefined,
    releases: node ? [
      ...history.releases.filter((item) => resourceId(item.id)).map((item) => ({
        id, name: node.name + ' release ' + releaseNumber(item.id), releaseId: item.id,
      })),
      ...(info.releases?.filter((item) => item.id !== id) ?? []),
    ] : info.releases,
  }, project, sandboxId)
  const navigate = useNavigate()
  const [change, setChange] = useState<Change>()
  const refresh = useRefreshProduction(service?.environment.project.slug)
  const done = (next?: string) => {
    setChange(undefined)
    if (next) {
      refresh()
      void navigate({ to: '/hosting/apps/$sandboxId/releases/$releaseId', state: true, params: { sandboxId, releaseId: next } })
    } else void navigate({ to: '/hosting/apps/$sandboxId', state: true, params: { sandboxId } })
  }
  const loading = <DetailLoading kind={releaseId ? 'Release' : 'App'} tab={search.tab} />
  if (scope.query.isPending || (project && !service)) return loading
  if (data.accessError) return <DetailMessage title="Couldn’t check your access" retry={data.retryAccess} />
  if (!access.sandboxes) return <DetailMessage title="You don’t have access to this app" />
  if (resourceId(sandboxId) && releaseId !== undefined && !resourceId(releaseId)) {
    return <DetailMessage title="Release not found" appId={sandboxId} />
  }
  if (!valid || missing) return <DetailMessage title="App not found">It may have been removed from this instance.</DetailMessage>
  if (machine.isError || capability.isError) {
    return <DetailMessage title="Couldn’t load the app" retry={() => { void machine.refetch(); void capability.refetch() }} />
  }
  if (capability.data?.enabled === false) return <DetailMessage title="App hosting is off for this instance" />
  if (history.error) return <DetailMessage title={releaseId ? 'Couldn’t load the release' : 'Couldn’t load the app'} retry={history.refetch} />
  if (!enabled || !instance || !app || !history.verified || !capability.data) return loading
  if (releaseId && (!release || release.id !== releaseId)) return <DetailMessage title="Release not found" appId={id} />
  if (!node) return (
    <DetailMessage title="No app on this sandbox">
      <Link to="/deployments/sandboxes/$sandboxId" params={{ sandboxId: id }} className="hd-link">Open sandbox</Link>
    </DetailMessage>
  )

  const edit = scope.editApp(id) && (!service || service.caps.production)
  const deploy = edit && !blockedReason(app, isSandboxRunning(instance)) && networkRule(sandboxNetworkMode(instance)) !== 'deny' &&
    (!node.worker || capability.data.workers) ? setChange : undefined
  const detail: AppDetail = {
    data, node, app, history, capabilities: capability.data, machine: instance, edit, deploy, done,
    current: history.releases.find((item) => isCurrent(item, app)),
  }
  return (
    <DatabaseAccess.Provider value={{ create: access.create, edit: scope.editDatabase }}>
      <AppAssets app={node} showPreview={service ? !tab || tab === 'releases' : releaseId ? app.active_release === releaseId : !search.tab}>
        {service ? <AppTabs detail={detail} search={{ ...search, tab }} service={service} /> : (
          <div className="hosting-page hd-page" {...replayMask}>
            {scope.policy.isError && access.deploy && <Retry onRetry={scope.policy.refetch}>Couldn’t check production access.</Retry>}
            {releaseId && release
              ? <HostingRelease detail={detail} release={release} />
              : <AppTabs detail={detail} search={search} />}
          </div>
        )}
        {palette}
        {change && deploy && (
          <Dialog open onOpenChange={(open) => { if (!open) setChange(undefined) }}>
            <DialogContent className="hd-dialog flex! max-h-[90dvh] flex-col overflow-y-auto p-0! sm:max-w-[46rem]" {...replayBlock}>
              <DialogTitle className="sr-only">{change.rollbackId ? 'Roll back' : change.fromId ? 'Deploy again' : 'New deployment'}</DialogTitle>
              <DialogDescription className="sr-only">Review the deployment before confirming.</DialogDescription>
              <SandboxProvider initialSandboxId={id} pinned liveInventory={!service}>
                <GitHubPickerScope.Provider value={service?.scope}>
                  <DeploymentNew sandboxId={id} worker={node.worker} {...change} onCancel={() => setChange(undefined)} onDone={done} />
                </GitHubPickerScope.Provider>
              </SandboxProvider>
            </DialogContent>
          </Dialog>
        )}
      </AppAssets>
    </DatabaseAccess.Provider>
  )
}

function AppMenu({ detail }: { detail: AppDetail }) {
  const { node, deploy, current, capabilities } = detail
  const params = { sandboxId: node.id }
  const address = node.host && publicAddress('https://' + node.host)
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button type="button" aria-label="App actions" className="hd-icon"><Ellipsis aria-hidden size={17} /></button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {address && <DropdownMenuItem asChild>
          <a href={address.href} className="max-w-64 truncate" target="_blank" rel="noreferrer" {...replayBlock}>Open {address.host}</a>
        </DropdownMenuItem>}
        {deploy && <DropdownMenuItem onSelect={() => deploy({})}>New deployment</DropdownMenuItem>}
        {deploy && capabilities.managedReleases && current && canRedeploy(current) && (
          <DropdownMenuItem onSelect={() => deploy({ fromId: current.id })}>Deploy again</DropdownMenuItem>
        )}
        <DropdownMenuItem asChild><Link to="/hosting/apps/$sandboxId" state params={params} hash="releases">Releases</Link></DropdownMenuItem>
        <DropdownMenuItem asChild><Link to="/deployments/sandboxes/$sandboxId" params={params}>Open sandbox</Link></DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function ServiceAction({ detail }: { detail: AppDetail }) {
  const { app, node, history, current, capabilities, deploy } = detail
  const latest = history.releases[0]
  if (app.pending_release || node.status === 'Building') {
    // Unpublishing would also take down the release still serving traffic.
    return <button type="button" className="hosting-control" disabled>Cancel <span className="hd-meta">Coming soon</span></button>
  }
  const failed = latest?.state === 'failed'
  const source = failed ? latest : current
  if ((failed || node.worker) && source && canRedeploy(source) && capabilities.managedReleases) return (
    <button type="button" className="hosting-control" disabled={!deploy}
      title={!detail.edit ? ownerOnly : undefined} onClick={() => deploy?.({ fromId: source.id })}>
      <RotateCw size={14} aria-hidden />{failed ? 'Retry' : 'Redeploy'}
    </button>
  )
  const host = node.verified && node.domain || node.host
  const link = host && !node.worker && node.status === 'Live' && publicAddress('https://' + host)
  return link ? <a {...replayBlock} href={link.href} className="hosting-control" rel="noreferrer" target="_blank">Open</a> : null
}

function AppTabs({ detail, search, service }: { detail: AppDetail; search: AppSearch; service?: ProjectService }) {
  const { node, app, capabilities, edit, data } = detail
  const { id, status, worker } = node
  const canVariables = edit && capabilities.variables && (!worker || capabilities.workers)
  const tabs: { tab?: AppSearch['tab']; title: string; locked?: string }[] = [
    { title: worker ? 'Output' : 'App' },
    ...(service ? [{ tab: 'releases', title: 'Releases' }] as const : []),
    { tab: 'logs', title: 'Logs' }, { tab: 'load', title: 'Load' },
    ...(canVariables || service ? [{ tab: 'variables', title: 'Variables',
      locked: canVariables ? undefined : !edit ? ownerOnly : 'Unavailable on this machine' }] as const : []),
    ...(!worker ? [{ tab: 'domains', title: 'Domains' }] as const : []),
    ...(service ? [{ tab: 'shell', title: 'Shell', locked: edit ? undefined : ownerOnly }] as const : []),
    { tab: 'settings', title: 'Settings' },
  ]
  const active = tabs.find((item) => item.tab === search.tab && !item.locked)
  const latest = detail.history.releases[0]
  const serving = app.active_release && app.healthy && status === 'Building'
  const selected = (serving ? app.active_release : app.pending_release) || app.active_release || latest?.id
  const mark = <AppMark app={node} className="size-7" />
  const state = <StateDot label={status} waiting={status === 'Building'} positive={status === 'Live' || status === 'Running'} negative={!!node.attention && status !== 'Live'} />
  const release = selected && <Link className="hd-link" to="/hosting/apps/$sandboxId/releases/$releaseId" state
    params={{ sandboxId: id, releaseId: selected }}>Release {releaseNumber(selected)}{serving && ' stays live'}</Link>
  const body = (
    <>
      <DetailTabs active={active?.tab ?? 'app'} center={!!service}>
        {tabs.map(({ tab, title, locked }) => locked ? <LockedTab key={title} name={title} reason={locked} /> : (
          <Link key={title} to="/hosting/apps/$sandboxId" state params={{ sandboxId: id }} search={{ tab }}
            activeOptions={{ exact: true, explicitUndefined: true }}
            aria-current={active?.tab === tab ? 'page' : undefined} data-tab-on={active?.tab === tab ? '' : undefined}>
            {title}
          </Link>
        ))}
      </DetailTabs>
      {service && data.scope.policy.isError && data.access.deploy &&
        <Retry onRetry={data.scope.policy.refetch}>Couldn’t check production access.</Retry>}
      {service && !edit && (search.tab === 'settings' || !active) && <ReadOnlyBar />}
      {!search.tab && latest?.state === 'failed' && latest.id !== selected && (
        <div className="hd-retry mb-4" role="status">
          <span className="flex-1">Release {releaseNumber(latest.id)} failed.</span>
          <Link className="hosting-control" to="/hosting/apps/$sandboxId/releases/$releaseId" state
            params={{ sandboxId: id, releaseId: latest.id }}>View failure</Link>
        </div>
      )}
      {!active ? (
        <div className="hd-empty" role="status">
          {data.access.deploy && data.scope.policy.isPending ? 'Checking access…' : 'This section is unavailable for this app.'}
        </div>
      ) : active.tab === 'releases' ? <ReleaseList detail={detail} service={service} expandable />
        : active.tab === 'logs' ? <AppLogs detail={detail} />
        : active.tab === 'load' ? <><Load detail={detail} />
          {service && <button type="button" className="hosting-control mt-4" disabled>Restarts <span className="hd-meta">Coming soon</span></button>}</>
        : active.tab === 'variables' ? <Variables detail={detail} search={search} project={!!service} />
        : active.tab === 'domains' ? <Domains detail={detail} />
        : active.tab === 'shell' && edit ? <ServiceShell machine={detail.machine} />
        : active.tab === 'settings' ? service ? <ProjectAppSettings detail={detail} service={service} /> : <AppSettings detail={detail} />
        : <AppHome detail={detail} separateReleases={!!service} />}
    </>
  )
  if (service) {
    const host = node.host || (node.verified && node.domain) ||
      (status === 'Building' && service.model.map.apps.find((item) => item.id === id)?.host)
    const address = worker || !host ? <span className="hd-address"><Lock size={13} aria-hidden />
      {worker ? 'Private, worker' : 'No address yet'}</span> :
      <span className="hd-address"><Globe size={13} aria-hidden /><span className="truncate">{host}</span></span>
    return <ServiceFrame service={service} mark={mark} status={<>{state}{release}</>} address={address}
      action={<ServiceAction detail={detail} />}>{body}</ServiceFrame>
  }
  return (
    <>
      <DetailHeading name={node.name} mark={mark} status={state} actions={<AppMenu detail={detail} />}>{release}</DetailHeading>
      {body}
    </>
  )
}
