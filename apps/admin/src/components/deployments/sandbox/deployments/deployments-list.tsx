/**
 * A sandbox's deployments, newest first: one row per deployment with its
 * status, what was deployed, the branch, who triggered it, when and how
 * long it took. The release serving traffic is marked Current. The
 * sentence underneath says what the application is doing right now.
 */
import { useHostingRedesign } from '@/lib/hosting-redesign'
import { Rocket, Search } from 'lucide-react'
import type { ReactNode } from 'react'
import { RelativeTime } from '@everstack/admin-core'
import { Button } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { SkelRows } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ListError } from '@/components/layout/shell/list-error'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
import { replayBlock, replayMask } from '@/lib/replay-privacy'
import type { AppStatus, Release } from '@/server/sandbox-app'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { PHRASE, Sep, StatusLine, StatusRight, Strong } from '../status-line'
import {
  canRedeploy,
  canRollBack,
  gatewayWasBusy,
  commitTitle,
  commitUrl,
  durationWords,
  isCurrent,
  isWorkerApp,
  isWorkerRelease,
  kindLabel,
  refWords,
  releaseDuration,
  releaseFilter,
  releaseIsBusy,
  releaseKind,
  releaseMatches,
  releaseStatus,
  repoName,
  shortSha,
  type ReleaseFilter,
} from './release-model'
import { INFO_BADGE, Status, type StatusName } from './status'
import { useActors, useDeployCapabilities, useDeployments, useNow, type Actor } from './use-deployments'

/** What was deployed, on one line: the commit and its message, or the kind of source. */
function SourceCell({ release, status, worker }: { release: Release; status: StatusName; worker: boolean }) {
  const kind = releaseKind(release)
  const sha = shortSha(release)
  const title = commitTitle(release)
  return (
    <div className="flex min-w-0 items-center gap-2.5">
      {worker && <span className={INFO_BADGE}>Worker</span>}
      {kind === 'github' ? (
        <>
          {sha && <span className="shrink-0 font-mono text-sm font-medium text-brand-main-50">{sha}</span>}
          <span className={title || !sha ? 'min-w-0 truncate text-sm text-brand-main-200' : 'min-w-0 truncate font-mono text-xs text-brand-main-400'} {...replayMask}>
            {title || repoName(release.repo)}
          </span>
        </>
      ) : (
        <>
          <span className="shrink-0 text-sm font-medium text-brand-main-50">{kindLabel(kind)}</span>
          <span className="min-w-0 truncate font-mono text-xs text-brand-main-400" {...replayMask}>
            {kind === 'workspace' ? release.start : `port ${release.port}`}
          </span>
        </>
      )}
      {(status === 'failed' || status === 'unhealthy') && release.detail && (
        gatewayWasBusy(release) ? (
          <span {...replayBlock} title={release.detail} className="shrink-0 text-sm text-brand-main-300">
            Gateway busy, try again
          </span>
        ) : (
          <span {...replayBlock} title={release.detail} className="min-w-0 truncate text-sm text-danger">
            {release.detail}
          </span>
        )
      )}
    </div>
  )
}

export function ActorName({ actor }: { actor: Actor | undefined }) {
  if (!actor) return <span className="text-brand-main-450">Unknown</span>
  if (!actor.known) {
    // An id nobody here can be named by: an API key's, or a member who has left.
    return (
      <span title={actor.name} className="font-mono text-xs text-brand-main-400" {...replayBlock}>
        {actor.name.length > 12 ? `${actor.name.slice(0, 8)}…` : actor.name}
      </span>
    )
  }
  return (
    <span className="truncate text-brand-main-200" {...replayMask}>
      {actor.you ? 'You' : actor.name}
    </span>
  )
}

/** The application's state as the sentence under the list says it. */
export function appStatusName(app: AppStatus, worker = isWorkerApp(app)): { name: StatusName; label?: string } {
  if (app.published) return app.healthy === false || app.status === 'unhealthy' ? { name: 'unhealthy' } : { name: 'live' }
  if (app.pending_release) return app.status === 'queued' ? { name: 'queued' } : { name: 'building' }
  return { name: 'stale', label: worker ? 'Inactive' : 'Not published' }
}

function DeploymentsFooter({
  app,
  shown,
  total,
  hasOlder,
  loadingOlder,
  onLoadOlder,
  onVariables,
}: {
  app: AppStatus
  shown: number
  total: number
  hasOlder: boolean
  loadingOlder: boolean
  onLoadOlder: () => void
  onVariables?: () => void
}) {
  const worker = useHostingRedesign() && isWorkerApp(app)
  const state = appStatusName(app, worker)
  const targets = app.targets ?? []
  const ready = targets.filter((target) => target.ready).length
  let host = ''
  try {
    host = app.url ? new URL(app.url).host : ''
  } catch {
    host = app.url ?? ''
  }
  return (
    <StatusLine label="Application status">
      <Status name={state.name}>{state.label}</Status>
      {worker && (
        <>
          <Sep />
          <span>Private worker</span>
        </>
      )}
      {!worker && app.published && app.url && (
        <>
          <Sep />
          <a href={app.url} target="_blank" rel="noopener noreferrer" className={PHRASE} {...replayBlock}>
            {host}
          </a>
        </>
      )}
      {!worker && app.published && !!app.port && (
        <>
          <Sep />
          <span>
            port <Strong>{app.port}</Strong>
          </span>
          <Sep />
          <span>{app.keep_running ? 'always running' : 'sleeps when idle'}</span>
        </>
      )}
      {!worker && targets.length > 0 && (
        <>
          <Sep />
          <span>
            <Strong>{ready}</Strong> of <Strong>{targets.length}</Strong> {targets.length === 1 ? 'replica' : 'replicas'} ready
          </span>
        </>
      )}
      {!worker && app.domain && (
        <>
          <Sep />
          <span>
            <Strong><span {...replayMask}>{app.domain}</span></Strong> {app.domain_verified ? 'DNS verified' : 'DNS verification expired'}
          </span>
        </>
      )}
      {onVariables && (
        <>
          <Sep />
          <button type="button" className={PHRASE} onClick={onVariables}>Variables</button>
        </>
      )}
      <StatusRight>
        <span>
          {shown === total ? (
            <>
              <Strong>{total.toLocaleString()}</Strong> {total === 1 ? 'deployment' : 'deployments'}
            </>
          ) : (
            <>
              <Strong>{shown.toLocaleString()}</Strong> of <Strong>{total.toLocaleString()}</Strong> shown
            </>
          )}
        </span>
        {hasOlder && (
          <>
            <Sep />
            <button type="button" className={PHRASE} disabled={loadingOlder} onClick={onLoadOlder}>
              {loadingOlder ? 'Loading older' : 'Load older'}
            </button>
          </>
        )}
      </StatusRight>
    </StatusLine>
  )
}

export function DeploymentsList({
  sandboxId,
  query,
  show,
  onClear,
  onOpen,
  onRedeploy,
  onRollBack,
  onVariables,
  newAction,
}: {
  sandboxId: string
  /** The search box's words. */
  query: string
  /** The status the Filter menu narrowed the list to. */
  show: ReleaseFilter | undefined
  /** Drops the search and the filter. */
  onClear: () => void
  /** Opens a deployment's page. */
  onOpen?: (release: Release) => void
  /** Starts a new deployment from this one's source and settings. */
  onRedeploy?: (release: Release) => void
  /** Starts a rollback to this release. */
  onRollBack?: (release: Release) => void
  /** Opens the application's runtime variables. */
  onVariables?: () => void
  /** The empty list's one action: New deployment. */
  newAction?: ReactNode
}) {
  const redesign = useHostingRedesign()
  const capabilities = useDeployCapabilities(sandboxId)
  const { app, releases, isLoading, error, refetch, isFetching, hasOlder, loadOlder, isLoadingOlder } = useDeployments(sandboxId)
  const actorOf = useActors()
  const now = useNow(releases.some((release) => release.state === 'building'))

  if (capabilities.data && !capabilities.data.enabled) {
    return (
      <ListEmpty icon={Rocket} title="Deployments are not available here">
        Application hosting is not turned on for this gateway.
      </ListEmpty>
    )
  }

  if (isLoading || capabilities.isLoading) {
    return (
      <div className="flex min-h-0 flex-1 flex-col">
        <SkelRows count={5} label="Loading deployments" lead="dot" lines={1} meta flush className="es-rule-b" />
      </div>
    )
  }

  if (error && !app) {
    return <ListError title="Couldn't load deployments" error={error} onRetry={refetch} retrying={isFetching} />
  }
  if (!app) return null

  if (releases.length === 0) {
    return (
      <ListEmpty icon={Rocket} title="No deployments yet" action={newAction}>
        {!redesign ? (
          <>
            Deploy a GitHub repository, a command in this sandbox's workspace, or a port that is already listening. Every
            deployment is kept here, with the release that is serving traffic marked.
          </>
        ) : (
          <>
            {isWorkerApp(app)
              ? 'Deploy a private worker from GitHub or the workspace.'
              : capabilities.data?.workers
                ? 'Deploy a web service or private worker from GitHub or the workspace, or publish a running port.'
                : 'Deploy a GitHub repository, a command in this sandbox’s workspace, or a port that is already listening.'}
            {' '}Every deployment is kept here, with the active release marked.
          </>
        )}
      </ListEmpty>
    )
  }

  const rows = releases.filter(
    (release) => releaseMatches(release, query, redesign ? app : undefined) && (!show || releaseFilter(releaseStatus(release, app)) === show),
  )

  const columns: ColumnConfig<Release>[] = [
    {
      id: 'status',
      header: 'Status',
      width: 176,
      minWidth: 150,
      render: (release) => (
        <span className="flex min-w-0 items-center gap-2">
          <Status name={releaseStatus(release, app)} />
          {isCurrent(release, app) && <span className={INFO_BADGE}>Current</span>}
        </span>
      ),
    },
    {
      id: 'deployment',
      header: 'Deployment',
      sizing: 'fluid',
      minWidth: 260,
      render: (release) => <SourceCell release={release} status={releaseStatus(release, app)} worker={redesign && isWorkerRelease(release, app)} />,
    },
    {
      id: 'branch',
      header: 'Branch',
      width: 170,
      minWidth: 130,
      render: (release) => {
        const ref = refWords(release)
        if (!ref) return null
        return (
          <span className="flex min-w-0 items-center gap-1.5 text-brand-main-200">
            <Iconify.Icon aria-hidden icon="lucide:git-branch" className="size-3.5 shrink-0 text-brand-main-400" />
            <span className={release.ref && release.ref !== 'HEAD' ? 'min-w-0 truncate font-mono text-xs' : 'min-w-0 truncate'} {...replayMask}>
              {ref}
            </span>
          </span>
        )
      },
    },
    {
      id: 'by',
      header: 'Triggered by',
      width: 150,
      minWidth: 120,
      render: (release) => <ActorName actor={actorOf(release.created_by)} />,
    },
    {
      id: 'when',
      header: 'When',
      width: 130,
      minWidth: 110,
      render: (release) => <RelativeTime value={release.created_at} />,
    },
    {
      id: 'duration',
      header: 'Duration',
      width: 100,
      minWidth: 90,
      align: 'right' as const,
      render: (release) => (
        <span className={releaseIsBusy(release) ? 'tabular-nums text-brand-main-200' : 'tabular-nums text-brand-main-400'}>
          {durationWords(releaseDuration(release, now))}
        </span>
      ),
    },
    {
      id: 'actions',
      header: '',
      width: 48,
      minWidth: 48,
      maxWidth: 48,
      resizable: false,
      render: (release) => {
        const url = commitUrl(release)
        const redeploy = onRedeploy && canRedeploy(release)
        const rollBack = onRollBack && canRollBack(release, app)
        return (
          <RowMenu label="Deployment actions">
            {onOpen && <RowMenuItem icon="lucide:arrow-up-right" label="Open deployment" onSelect={() => onOpen(release)} />}
            {redeploy && <RowMenuItem icon="lucide:rotate-cw" label="Redeploy" onSelect={() => onRedeploy(release)} />}
            {rollBack && <RowMenuItem icon="lucide:undo-2" label="Roll back to this release" onSelect={() => onRollBack(release)} />}
            {url && <RowMenuItem icon="mdi:github" label="View commit on GitHub" onSelect={() => window.open(url, '_blank', 'noopener,noreferrer')} />}
            <RowMenuItem icon="lucide:copy" label="Copy deployment ID" onSelect={() => void navigator.clipboard?.writeText(release.id)} />
          </RowMenu>
        )
      },
    },
  ]

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="min-h-0 flex-1 overflow-hidden">
        {rows.length === 0 ? (
          <ListEmpty
            icon={Search}
            title="No deployment matches"
            action={
              <Button variant="outline" onClick={onClear}>
                Show all deployments
              </Button>
            }
          >
            {hasOlder
              ? 'Nothing loaded so far matches. Older deployments have not been loaded yet.'
              : query.trim()
                ? 'Nothing here has those words in its commit, message, branch or repository.'
                : 'None are in that state right now.'}
          </ListEmpty>
        ) : (
          <ResponsiveTable
            tableId="deployments.sandbox.releases"
            columns={columns}
            data={rows}
            rowKey={(release) => release.id}
            onRowClick={onOpen}
            rowClassName={onOpen ? 'group cursor-pointer transition-colors hover:bg-[var(--es-hover)]' : 'group'}
            minTableWidth="100%"
            forceLeftAlign
            onScrollNearEnd={hasOlder ? loadOlder : undefined}
            isLoadingMore={isLoadingOlder}
          />
        )}
      </div>
      <DeploymentsFooter
        app={app}
        shown={rows.length}
        total={releases.length}
        hasOlder={!!hasOlder}
        loadingOlder={isLoadingOlder}
        onLoadOlder={loadOlder}
        onVariables={capabilities.data?.variables ? onVariables : undefined}
      />
    </div>
  )
}
