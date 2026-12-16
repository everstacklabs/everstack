import { Link, useLocation, useNavigate } from '@tanstack/react-router'
import { useState } from 'react'
import { ui } from '@everstack/ui'
import { Ellipsis } from 'lucide-react'
import { DeploymentNew } from '@/components/deployments/sandbox/deployments/deployment-new'
import { blockedReason, canRedeploy, isCurrent } from '@/components/deployments/sandbox/deployments/release-model'
import { DatabaseAccess } from '@/components/deployments/sandbox/deployments/use-app-variables'
import { useDeployCapabilities, useDeployment } from '@/components/deployments/sandbox/deployments/use-deployments'
import { isSandboxRunning, sandboxPhase } from '@/components/deployments/sandbox/lifecycle'
import { SandboxProvider } from '@/components/deployments/sandbox/sandbox-context'
import { networkRule, sandboxNetworkMode } from '@/components/deployments/sandbox/sandbox-model'
import { hostingSection } from '@/components/layout/shell/hosting-targets'
import { useSandboxInstance } from '@/hooks/deployments/use-sandbox'
import { replayBlock, replayMask } from '@/lib/replay-privacy'
import { publicAddress } from '@/lib/hosting-address'
import { SandboxAppError } from '@/server/sandbox-app'
import { AppAssets, AppMark } from './app-card'
import { type AppDetail, type Change, releaseNumber } from './app-detail'
import { AppHome, AppSettings, Domains, Variables } from './app-panels'
import { AppLogs, Load } from './app-output'
import { DetailHeading, DetailLoading, DetailMessage, DetailTabs, Retry, StateDot } from './detail-parts'
import { resourceId, type AppSearch } from './hosting-search'
import { HostingRelease } from './hosting-release'
import { useDetailProject, usePublishDetail } from './project-navigation'
import { hostingInfo } from './map-facts'
import { appSnapshot, buildMap } from './map-model'
import { useHostingMap } from './use-hosting-map'

const { Dialog, DialogTitle, DialogContent, DialogDescription, DropdownMenu, DropdownMenuTrigger,
  DropdownMenuContent, DropdownMenuItem } = ui

type Props = { sandboxId: string; releaseId?: string; search?: AppSearch }

export function HostingApp({ sandboxId, releaseId, search = {} }: Props) {
  const project = useDetailProject('app', sandboxId)
  const data = useHostingMap(0, { appId: sandboxId, project })
  const { scope, access } = data
  const valid = resourceId(sandboxId) && (releaseId === undefined || resourceId(releaseId))
  const id = valid && access.sandboxes ? sandboxId : ''
  const machine = useSandboxInstance(id || undefined, { fresh: true })
  const capability = useDeployCapabilities(id, { watch: true })
  const enabled = id && machine.isSuccess && capability.isSuccess && capability.data.enabled
  const history = useDeployment(enabled ? id : '', enabled ? releaseId ?? '' : '', { verify: true })
  const { app, release } = history
  const instance = machine.data
  const missing = capability.data?.missing || (instance && (sandboxPhase(instance) === 'deleted' || instance.id !== id)) ||
    (machine.error && /\b404\b|not_found/i.test(machine.error.message)) ||
    (history.error instanceof SandboxAppError && history.error.status === 404)
  const node = enabled && instance && app && history.verified && !history.error && !missing
    ? buildMap([{ sandbox: instance, app: appSnapshot(app) }], data.map.databases, []).apps[0] : undefined
  const hash = useLocation({ select: (location) => location.hash })
  const active = hostingSection(search.tab, hash, releaseId)
  const info = hostingInfo(data, node)
  if (node && scope.editApp(id) && capability.data?.variables && (!node.worker || capability.data.workers)) {
    info.variables.unshift({ id, name: node.name })
  }
  usePublishDetail({
    ...info, active,
    crumb: releaseId && release && node ? 'release ' + releaseNumber(release.id) : node?.name,
    parent: releaseId && release && node ? { id, name: node.name } : undefined,
    releases: node ? [
      ...history.releases.filter((item) => resourceId(item.id)).map((item) => ({
        id, name: node.name + ' release ' + releaseNumber(item.id), releaseId: item.id,
      })),
      ...(info.releases?.filter((item) => item.id !== id) ?? []),
    ] : info.releases,
  }, project, sandboxId)
  const navigate = useNavigate()
  const [change, setChange] = useState<Change>()
  const done = (next?: string) => {
    setChange(undefined)
    if (next) void navigate({ to: '/hosting/apps/$sandboxId/releases/$releaseId', state: true, params: { sandboxId, releaseId: next } })
    else void navigate({ to: '/hosting/apps/$sandboxId', state: true, params: { sandboxId } })
  }
  const loading = <DetailLoading kind={releaseId ? 'Release' : 'App'} tab={search.tab} />
  if (scope.query.isPending) return loading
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

  const edit = scope.editApp(id)
  const deploy = edit && !blockedReason(app, isSandboxRunning(instance)) && networkRule(sandboxNetworkMode(instance)) !== 'deny' &&
    (!node.worker || capability.data.workers) ? setChange : undefined
  const detail: AppDetail = {
    data, node, app, history, capabilities: capability.data, machine: instance, edit, deploy, done,
    current: history.releases.find((item) => isCurrent(item, app)),
  }
  return (
    <DatabaseAccess.Provider value={{ create: access.create, edit: scope.editDatabase }}>
      <AppAssets app={node} showPreview={releaseId ? app.active_release === releaseId : !search.tab}>
        <div className="hosting-page hd-page" {...replayMask}>
          {scope.policy.isError && access.deploy && <Retry onRetry={scope.policy.refetch}>Couldn’t check production access.</Retry>}
          {releaseId && release
            ? <HostingRelease detail={detail} release={release} />
            : <AppTabs detail={detail} search={search} />}
          {change && deploy && (
            <Dialog open onOpenChange={(open) => { if (!open) setChange(undefined) }}>
              <DialogContent className="hd-dialog flex! max-h-[90dvh] flex-col overflow-y-auto p-0! sm:max-w-[46rem]" {...replayBlock}>
                <DialogTitle className="sr-only">{change.rollbackId ? 'Roll back' : change.fromId ? 'Deploy again' : 'New deployment'}</DialogTitle>
                <DialogDescription className="sr-only">Review the deployment before confirming.</DialogDescription>
                <SandboxProvider initialSandboxId={id} pinned>
                  <DeploymentNew sandboxId={id} worker={node.worker} {...change} onCancel={() => setChange(undefined)} onDone={done} />
                </SandboxProvider>
              </DialogContent>
            </Dialog>
          )}
        </div>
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

function AppTabs({ detail, search }: { detail: AppDetail; search: AppSearch }) {
  const { node, app, capabilities, edit, data } = detail
  const { id, status, worker } = node
  const tabs = [
    { tab: undefined, title: worker ? 'Output' : 'App' }, { tab: 'logs', title: 'Logs' }, { tab: 'load', title: 'Load' },
    ...(edit && capabilities.variables && (!worker || capabilities.workers) ? [{ tab: 'variables', title: 'Variables' }] as const : []),
    ...(!worker ? [{ tab: 'domains', title: 'Domains' }] as const : []),
    { tab: 'settings', title: 'Settings' },
  ] as const
  const active = tabs.find((item) => item.tab === search.tab)
  const latest = detail.history.releases[0]
  const serving = app.active_release && app.healthy && status === 'Building'
  const selected = (serving ? app.active_release : app.pending_release) || app.active_release || latest?.id
  return (
    <>
      <DetailHeading name={node.name} mark={<AppMark app={node} className="size-7" />}
        status={<StateDot label={status} positive={status === 'Live' || status === 'Running'} negative={!!node.attention && status !== 'Live'} />}
        actions={<AppMenu detail={detail} />}>
        {selected && <Link className="hd-link" to="/hosting/apps/$sandboxId/releases/$releaseId" state
          params={{ sandboxId: id, releaseId: selected }}>Release {releaseNumber(selected)}{serving && ' stays live'}</Link>}
      </DetailHeading>
      <DetailTabs active={active?.tab ?? 'app'}>
        {tabs.map(({ tab, title }) => (
          <Link key={title} to="/hosting/apps/$sandboxId" state params={{ sandboxId: id }} search={{ tab }}
            activeOptions={{ exact: true, explicitUndefined: true }}
            aria-current={active?.tab === tab ? 'page' : undefined} data-tab-on={active?.tab === tab ? '' : undefined}>
            {title}
          </Link>
        ))}
      </DetailTabs>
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
      ) : active.tab === 'logs' ? <AppLogs detail={detail} />
        : active.tab === 'load' ? <Load detail={detail} />
        : active.tab === 'variables' ? <Variables detail={detail} search={search} />
        : active.tab === 'domains' ? <Domains detail={detail} />
        : active.tab === 'settings' ? <AppSettings detail={detail} />
        : <AppHome detail={detail} />}
    </>
  )
}
