import { Fragment, useEffect, useRef, useState } from 'react'
import { Link, useLocation } from '@tanstack/react-router'
import { Check, ChevronRight, Circle, Clock, X } from 'lucide-react'
import {
  canRedeploy, canRollBack, commitTitle, commitUrl, durationWords, isCurrent, isWorkerRelease, kindLabel,
  refWords, releaseDuration, releaseIsBusy, releaseKind, releaseStatus, releaseSteps, repoName, shortSha,
} from '@/components/deployments/sandbox/deployments/release-model'
import { ReleaseOutput } from '@/components/deployments/sandbox/deployments/release-output'
import { statusLabel, statusTone } from '@/components/deployments/sandbox/deployments/status'
import { useActors, useNow } from '@/components/deployments/sandbox/deployments/use-deployments'
import { replayBlock } from '@/lib/replay-privacy'
import type { Release } from '@/server/sandbox-app'
import { AppCover, AppMark } from './app-card'
import { releaseNumber, type AppDetail } from './app-detail'
import { AppLogs, WorkerReleaseOutput } from './app-output'
import { Address, DetailHeading, StateDot } from './detail-parts'
import { PushDeploys } from './push-deploys'
import { excerpt, releaseAge } from './release-summary'
import './hosting-release.css'

type Props = { detail: AppDetail; release: Release }

function title(release: Release) {
  return excerpt(commitTitle(release)) || kindLabel(releaseKind(release))
}

function ReleaseState({ detail, release }: Props) {
  const state = releaseStatus(release, detail.app)
  const live = state === 'ready'
  const machineState = isCurrent(release, detail.app) &&
    ['Stopped', 'Sleeping', 'Archived', 'Error', 'Unhealthy'].includes(detail.node.status)
  const label = machineState ? detail.node.status : live ? 'Live' : state === 'retired' ? 'Replaced' : statusLabel(state)
  return <StateDot label={label} positive={live && !machineState}
    negative={statusTone(state) === 'bad' || label === 'Unhealthy' || label === 'Error'} />
}

function Author({ release, actor }: { release: Release; actor: ReturnType<typeof useActors> }) {
  const author = actor(release.created_by)
  const name = excerpt(release.commit_author) || (author?.known ? excerpt(author.name) : undefined)
  if (!name) return null
  const initials = name.split(/\s+/).slice(0, 2).map((part) => part[0]).join('').toUpperCase()
  return (
    <span className="hd-author">
      <span aria-hidden>{initials}</span>
      <span className="truncate">{name}</span>
    </span>
  )
}

function Rollback({ detail, release }: Props) {
  const { app, deploy, capabilities } = detail
  if (!deploy || !capabilities.managedReleases || !canRollBack(release, app)) return null
  return <button type="button" className="hosting-control" onClick={() => deploy({ rollbackId: release.id })}>Roll back</button>
}

function ReleaseSteps({ detail, release }: Props) {
  const [logs, setLogs] = useState(releaseIsBusy(release) || release.state === 'failed')
  const reason = excerpt(release.detail)
  return (
    <div className="service-steps" id={'steps-' + release.id} {...replayBlock}>
      {reason && <p className="hd-retry mb-2" role="status">{reason}</p>}
      <Steps detail={detail} release={release} />
      {releaseKind(release) !== 'running_port' && (
        <details open={logs} onToggle={(event) => setLogs(event.currentTarget.open)} className="hd-step">
          <summary>Build logs<ChevronRight className="ml-auto" size={14} aria-hidden /></summary>
          {logs && <ReleaseOutput sandboxId={detail.node.id} releaseId={release.id} live={releaseIsBusy(release)} />}
        </details>
      )}
    </div>
  )
}

export function ReleaseList({ detail, workerLines, expandable }: { detail: AppDetail; workerLines?: string[]; expandable?: boolean }) {
  const { history, node, app } = detail
  const selected = expandable ? history.release : undefined
  const [expanded, setExpanded] = useState(selected?.id)
  const releases = selected && !history.releases.some((item) => item.id === selected.id)
    ? [...history.releases, selected] : history.releases
  const actor = useActors(detail.data.access.workspace && (detail.capabilities.pushDeploys ||
    releases.some((item) => !!item.created_by && !item.commit_author)))
  const hash = useLocation({ select: (location) => location.hash })
  const list = useRef<HTMLElement>(null)
  useEffect(() => {
    // The initial fragment scroll may precede the async release history.
    if (expandable) {
      if (selected) list.current?.querySelector('[aria-expanded=true]')?.scrollIntoView?.({ block: 'nearest' })
    } else if (hash === 'releases') list.current?.scrollIntoView({ block: 'start' })
  }, [hash, expandable, selected?.id])
  return (
    <section id="releases" ref={list} className="hd-releases mt-9" aria-label="Releases">
      {!expandable && <h2 className="hd-title">Releases</h2>}
      {detail.capabilities.pushDeploys && !node.worker && app.published && app.active_release && (!detail.current || detail.current.repo) &&
        <PushDeploys key={node.id + '/' + app.active_release} detail={detail} actor={actor} />}
      {releases.length ? releases.map((item) => {
        const release = selected?.id === item.id ? selected : item
        const params = { sandboxId: node.id, releaseId: release.id }
        const current = isCurrent(release, app)
        const mark = <AppMark app={node} className="size-6" />
        const open = expandable && expanded === release.id
        const sha = excerpt(shortSha(release))
        const ref = excerpt(refWords(release))
        return (
          <Fragment key={release.id}>
            <div className="hd-release-row">
              <Link className="hd-release-source" to="/hosting/apps/$sandboxId/releases/$releaseId" state params={params}>
                <span className="hd-thumbnail">
                  {current && !node.worker ? <AppCover app={node} fallback={mark} /> :
                    current && workerLines?.length ? (
                      <span aria-hidden className="hd-thumbnail-output" {...replayBlock}>
                        {workerLines.map((line, i) => <span key={i} className="truncate">{line}</span>)}
                      </span>
                    ) : mark}
                </span>
                <span className="grid min-w-0">
                  <span className="truncate text-sm leading-[19px] font-medium text-brand-main-50">{title(release)}</span>
                  <span className="hd-meta flex min-w-0 items-center gap-1.5">
                    {expandable ? <span className="truncate">Release {releaseNumber(release.id)}{sha && ', ' + sha}{ref && ' on ' + ref}</span> :
                      <><AppMark app={node} className="size-3.5" />
                        <span className="truncate">{node.name}, release {releaseNumber(release.id)}</span></>}
                  </span>
                </span>
              </Link>
              <span className="hd-release-author"><Author actor={actor} release={release} /></span>
              <span className="hd-meta hd-release-time">{releaseAge(release.created_at)}</span>
              <div className="hd-release-actions">
                {releaseStatus(release, app) !== 'retired' && <ReleaseState detail={detail} release={release} />}
                {expandable ? (
                  <button type="button" className="hosting-control" aria-expanded={!!open}
                    aria-controls={open ? 'steps-' + release.id : undefined} onClick={() => setExpanded(open ? undefined : release.id)}>
                    Steps<span className="sr-only"> for release {releaseNumber(release.id)}</span>
                  </button>
                ) : (
                  <Link className="hosting-control ml-auto" to="/hosting/apps/$sandboxId/releases/$releaseId" state params={params}>
                    Details<span className="sr-only"> for release {releaseNumber(release.id)}</span>
                  </Link>
                )}
                {expandable && current && detail.deploy && detail.capabilities.managedReleases && canRedeploy(release) &&
                  <button type="button" className="hosting-control" onClick={() => detail.deploy?.({ fromId: release.id })}>Deploy again</button>}
                <Rollback detail={detail} release={release} />
              </div>
            </div>
            {open && <ReleaseSteps detail={detail} release={release} />}
          </Fragment>
        )
      }) : <div className="hd-empty">No releases yet.</div>}
      {history.hasOlder && (
        <button type="button" className="hosting-control mt-3" onClick={history.loadOlder} aria-busy={history.isLoadingOlder}>
          {history.isLoadingOlder ? 'Loading…' : 'Load older releases'}
        </button>
      )}
    </section>
  )
}

function Origin({ detail, release }: Props) {
  const actor = useActors(detail.data.access.workspace && !release.commit_author && !!release.created_by)
  const now = useNow(releaseIsBusy(release))
  const ref = excerpt(refWords(release), 1024)
  const sha = excerpt(shortSha(release))
  const url = commitUrl(release)
  const commit = url && /^https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/commit\/[a-f0-9]{7,64}$/i.test(url) ? url : undefined
  const elapsed = durationWords(releaseDuration(release, now)).replace(/(\d+)m /, '$1 min ')
  const by = release.commit_author || actor(release.created_by)?.known
  const repo = excerpt(repoName(release.repo))
  return (
    <section>
      <h2>Where it came from</h2>
      <dl className="hd-origin">
        {by && <><dt>By</dt><dd><Author actor={actor} release={release} /></dd></>}
        {sha && <><dt>Commit</dt><dd><code>{commit
          ? <a className="hd-link" target="_blank" rel="noreferrer" href={commit} {...replayBlock}>{sha}</a> : sha}</code></dd></>}
        {ref && <><dt>Branch</dt><dd><code>{ref}</code></dd></>}
        {!ref && !repo && <><dt>Source</dt><dd>{kindLabel(releaseKind(release))}</dd></>}
        {releaseAge(release.created_at) && <><dt>When</dt><dd>{releaseAge(release.created_at)}</dd></>}
        {elapsed && <><dt>Took</dt><dd>{elapsed}</dd></>}
      </dl>
    </section>
  )
}

function Steps({ detail, release }: Props) {
  const steps = releaseSteps(release, detail.app).filter((step) => step.applies)
  const repo = excerpt(repoName(release.repo))
  return (
    <section className="hd-section">
      <h2>Steps</h2>
      {steps.map((step) => {
        const tone = statusTone(step.status)
        const Icon = tone === 'good' ? Check : tone === 'bad' ? X : tone === 'busy' ? Clock : Circle
        const at = step.at && Number.isFinite(Date.parse(step.at)) ? new Date(step.at).toLocaleString() : undefined
        const label = step.status !== 'succeeded' ? step.label :
          step.name === 'checkout' && repo ? 'Cloned ' + repo :
            step.name === 'build' ? 'Built' : step.name === 'live' ? 'Took over' : step.label
        return (
          <details key={step.name} className="hd-step">
            <summary>
              <Icon size={15} aria-hidden className={tone === 'good' ? 'text-[var(--hosting-live)]' : tone === 'bad' ? 'text-danger' : 'text-brand-main-400'} />
              <span className="min-w-0 flex-1">{label}</span>
              <span className="hd-meta">{tone === 'good' ? durationWords(step.ms) : statusLabel(step.status)}</span>
              <ChevronRight aria-hidden size={14} />
            </summary>
            <div className="hd-meta pb-3 pl-[26px]">
              {step.label} · {statusLabel(step.status)}{at && ' · ' + at}
              {step.name === 'build' && <code className="block" {...replayBlock}>{excerpt(release.build)}</code>}
              {step.name === 'readiness' && <code className="block" {...replayBlock}>{excerpt(release.start)}</code>}
            </div>
          </details>
        )
      })}
    </section>
  )
}

export function HostingRelease({ detail, release }: Props) {
  const { node, app, capabilities, deploy } = detail
  const current = isCurrent(release, app)
  const worker = isWorkerRelease(release, app)
  const hasRuntime = current || !!release.live_at
  const reason = excerpt(release.detail)
  const params = { sandboxId: node.id }
  return (
    <>
      <DetailHeading name={title(release)} mark={<AppMark app={node} className="size-7" />}
        status={<ReleaseState detail={detail} release={release} />}
        actions={(
          <>
            {deploy && capabilities.managedReleases && canRedeploy(release) && (
              <button type="button" className="hosting-control" onClick={() => deploy({ fromId: release.id })}>Deploy again</button>
            )}
            <Rollback detail={detail} release={release} />
            <Link className="hosting-control" to="/hosting/apps/$sandboxId" state params={params}>
              <span className="max-w-56 truncate">Open {node.name}</span>
            </Link>
          </>
        )}>
        <Link to="/hosting/apps/$sandboxId" state params={params} className="hd-link">{node.name}, release {releaseNumber(release.id)}</Link>
      </DetailHeading>
      <div className="hd-columns">
        <div>
          {current && !worker && node.preview && (
            <div className="hd-box hd-section hosting-cover relative aspect-[1.9]">
              <AppCover app={node} />
            </div>
          )}
          {worker && hasRuntime && <WorkerReleaseOutput detail={detail} release={release} />}
          {reason && <p role="alert" className="hd-retry mb-4 text-danger" {...replayBlock}>{reason}</p>}
          <Steps detail={detail} release={release} />
          {releaseKind(release) !== 'running_port' && (
            <div className="hd-section" {...replayBlock}>
              <ReleaseOutput key={release.id} sandboxId={node.id} releaseId={release.id} live={releaseIsBusy(release)} />
            </div>
          )}
          {!worker && hasRuntime && (
            <section className="hd-section">
              <h2>Runtime output</h2>
              <AppLogs detail={detail} release={release} />
            </section>
          )}
        </div>
        <aside className="hd-rail">
          <Origin detail={detail} release={release} />
          {current && !worker && node.host && (
            <section>
              <h2>Serves</h2>
              <div className="grid gap-2 pt-1">
                <Address host={node.host} />
                {node.domain && node.verified && <Address host={node.domain} />}
              </div>
            </section>
          )}
          <Link className="hd-link hd-meta" to="/deployments/sandboxes/$sandboxId/deployments/$releaseId"
            params={{ ...params, releaseId: release.id }}>Deployment details and replicas</Link>
        </aside>
      </div>
    </>
  )
}
