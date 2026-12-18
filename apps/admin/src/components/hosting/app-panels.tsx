import { Link } from '@tanstack/react-router'
import { useState } from 'react'
import { ui } from '@everstack/ui'
import { ArrowUpRight, Globe } from 'lucide-react'
import { DomainForm } from '@/components/deployments/sandbox/deployments/deployment-domain'
import { DeploymentVariables, VariablesForm } from '@/components/deployments/sandbox/deployments/deployment-variables'
import { UnpublishConfirmation } from '@/components/deployments/sandbox/deployments/deployments-menu'
import { canRedeploy, isWorkerRelease } from '@/components/deployments/sandbox/deployments/release-model'
import { isSandboxRunning } from '@/components/deployments/sandbox/lifecycle'
import { SandboxProvider } from '@/components/deployments/sandbox/sandbox-context'
import { sandboxSpec, specWords } from '@/components/deployments/sandbox/sandbox-model'
import { replayBlock } from '@/lib/replay-privacy'
import { AppCover, AppMark } from './app-card'
import type { AppDetail } from './app-detail'
import { LatestOutput, WorkerPanel } from './app-output'
import { Uses } from './database-links'
import { Address, Setting, StateDot } from './detail-parts'
import type { AppSearch } from './hosting-search'
import { ReleaseList } from './hosting-release'
import { excerpt } from './release-summary'

const { Dialog, DialogContent, DialogTitle, DialogDescription } = ui

export function AppHome({ detail, separateReleases = false }: { detail: AppDetail; separateReleases?: boolean }) {
  const { node, data } = detail
  if (node.worker) return (
    <WorkerPanel detail={detail}>
      {(lines) => !separateReleases && <ReleaseList detail={detail} workerLines={lines} />}
    </WorkerPanel>
  )
  const rail = separateReleases || data.showDatabases || data.databasesPending || data.databaseError
  return (
    <>
      <div className={rail ? 'hd-columns' : undefined}>
        <div className="hd-box">
          <div className="flex h-11 min-w-0 items-center gap-3 border-b border-[var(--es-edge)] px-3.5 text-xs text-[var(--hosting-meta)]">
            {node.host ? <Address host={node.host} /> : <><Globe aria-hidden size={14} />App preview</>}
          </div>
          <div className="hosting-cover relative aspect-[1.7] rounded-none!">
            <AppCover app={node} />
          </div>
        </div>
        {rail && <aside className="hd-rail"><Uses detail={detail} />{separateReleases && <LatestOutput detail={detail} />}</aside>}
      </div>
      {!separateReleases && <ReleaseList detail={detail} />}
    </>
  )
}

export function Variables({ detail, search, project }: { detail: AppDetail; search: AppSearch; project?: boolean }) {
  const { node, current, machine, capabilities, app, done, deploy } = detail
  const key = JSON.stringify([node.id, search.database, search.disconnect])
  const cancel = () => done()
  if (current && canRedeploy(current) && (!node.worker || capabilities.workers)) {
    return (
      <VariablesForm key={key} sandboxId={node.id} databaseId={search.database} disconnectId={search.disconnect}
        app={app} current={current} servicesEnabled={capabilities.appServices}
        worker={isWorkerRelease(current, app)} running={isSandboxRunning(machine)} session={machine.sessionId}
        onDone={done} onCancel={cancel}
        appLabel={<span className="flex max-w-48 items-center gap-1.5 text-brand-main-200">
          <AppMark app={node} className="size-3.5" /><span className="truncate">{node.name}</span>
        </span>} />
    )
  }
  // The deployment editor handles unpublished saved links, including
  // version-checked detachment without creating a running deployment.
  return (
    <SandboxProvider initialSandboxId={node.id} pinned liveInventory={!project}>
      <DeploymentVariables key={key} sandboxId={node.id} databaseId={search.database}
        onDone={done} onCancel={cancel} onNew={deploy ? (databaseId) => deploy({ databaseId }) : undefined} />
    </SandboxProvider>
  )
}

export function Domains({ detail }: { detail: AppDetail }) {
  const { node, edit, app } = detail
  const [open, setOpen] = useState(false)
  const { host, domain, verified } = node
  if (!host && !domain) return <div className="hd-empty">This app has no public address.</div>
  return (
    <section className="-mt-5">
      {host && (
        <div className="hd-setting">
          <div className="flex min-w-0 flex-1 items-center gap-3">
            <Globe aria-hidden size={16} />
            <div className="min-w-0">
              <Address host={host} icon={false} />
              <p className="hd-meta">Free address from Everstack</p>
            </div>
          </div>
          <StateDot label={node.status} positive={node.status === 'Live'} negative={node.status === 'Unhealthy'} />
        </div>
      )}
      {domain && (
        <div className="hd-setting">
          <div className="flex min-w-0 flex-1 items-center gap-3">
            <Globe aria-hidden size={16} />
            <div className="min-w-0">
              <Address host={domain} icon={false} visit={verified === true} />
              <p className="hd-meta">{verified ? 'DNS verified' : 'Waiting for DNS'}</p>
            </div>
          </div>
          {verified ? <StateDot label={node.status} positive={node.status === 'Live'} /> : <span>Not connected</span>}
        </div>
      )}
      {edit && app.published && host && (
        <>
          <button className="hosting-control mt-3" type="button" onClick={() => setOpen(true)}>Add or change domains</button>
          <Dialog open={open} onOpenChange={setOpen}>
            <DialogContent className="hd-dialog flex! max-h-[90dvh] flex-col overflow-y-auto p-0! sm:max-w-[46rem]" {...replayBlock}>
              <DialogTitle className="sr-only">Custom domain</DialogTitle>
              <DialogDescription className="sr-only">Set a domain or verify its DNS records.</DialogDescription>
              <DomainForm key={app.domain} sandboxId={node.id} app={app} target={host} onDone={() => setOpen(false)} />
            </DialogContent>
          </Dialog>
        </>
      )}
    </section>
  )
}

export function AppSettings({ detail }: { detail: AppDetail }) {
  const { node, current, app, machine, data, edit, deploy, capabilities } = detail
  const [asking, setAsking] = useState(false)
  const params = { sandboxId: node.id }
  const size = specWords(sandboxSpec(machine))
  const remove = edit && data.scope.remove && (app.published || app.pending_release || app.active_release)
  const count = app.targets?.filter((target) => target.wanted).length
  // Naming the active worker in DeploymentNew repeats its original commands.
  // The new deployment form starts from the same worker and allows edits.
  const editSource = node.worker ? {} : { fromId: current?.id }
  const start = excerpt(current?.start)
  const build = excerpt(current?.build)
  return (
    <section className="-mt-5">
      {start && <Setting label="Start command" detail="Current release"><code {...replayBlock}>{start}</code></Setting>}
      {build && <Setting label="Build command" detail="Current release"><code {...replayBlock}>{build}</code></Setting>}
      <Setting label="Size" detail={size}>
        <Link to="/deployments/sandboxes/$sandboxId/settings" params={params} className="hosting-control">Sandbox settings</Link>
      </Setting>
      {!node.worker && (
        <>
          {app.port && <Setting label="Port"><code>{app.port}</code></Setting>}
          {app.health_path && <Setting label="Health path"><code {...replayBlock}>{excerpt(app.health_path)}</code></Setting>}
          {!!current?.minimum && <Setting label="Fewest copies">{current.minimum}</Setting>}
          {!!count && <Setting label="Copies" detail="Ready to serve">{app.targets?.filter((target) => target.wanted && target.ready).length} of {count}</Setting>}
          {!!current?.rpm && <Setting label="Requests per minute">{current.rpm}</Setting>}
        </>
      )}
      <Setting label="Deployment settings" detail={node.worker ? 'Source and commands' : 'Source, commands, health checks, replicas and request limits'}>
        {deploy && current && canRedeploy(current) && capabilities.managedReleases
          ? <button className="hosting-control" type="button" onClick={() => deploy(editSource)}>Edit and deploy</button>
          : <Link className="hosting-control" to="/deployments/sandboxes/$sandboxId/deployments" params={params}>View deployments</Link>}
      </Setting>
      <Setting label="Private network" detail="Ports and private connections">
        <Link className="hosting-control" to="/deployments/sandboxes/$sandboxId/network" params={params}>Network</Link>
      </Setting>
      {machine.backend === 'isolated' && <Setting label="Access" detail="Machine access and permissions">
        <Link className="hosting-control" to="/deployments/sandboxes/$sandboxId/settings" params={params}>Access settings</Link>
      </Setting>}
      <Setting label="Sandbox" detail="Files, terminal, history and machine controls">
        <Link className="hosting-control" to="/deployments/sandboxes/$sandboxId" params={params}>Open sandbox <ArrowUpRight aria-hidden size={14} /></Link>
      </Setting>
      {remove && (
        <section className="hd-section mt-9">
          <h2>{node.worker ? 'Deactivate' : 'Unpublish'} {node.name}</h2>
          <p className="hd-meta mb-3">{node.worker ? 'Stops this worker.' : 'Takes the app down.'} Its databases stay.</p>
          <button type="button" className="hosting-control" onClick={() => setAsking(true)}>{node.worker ? 'Deactivate worker' : 'Unpublish app'}</button>
          <UnpublishConfirmation sandboxId={node.id} worker={node.worker} open={asking} onClose={() => setAsking(false)} />
        </section>
      )}
    </section>
  )
}
