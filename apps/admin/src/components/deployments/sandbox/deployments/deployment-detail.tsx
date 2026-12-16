/**
 * One deployment, as a page: what was deployed and how it ended, the steps
 * it went through, the release's settings, and (for the release serving
 * traffic) the application's health. Redeploy and Roll back sit in the
 * page's header.
 */
import { useHostingRedesign } from '@/lib/hosting-redesign'
import { Search } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { RelativeTime } from '@everstack/admin-core'
import { Button } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { SkelRows } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ListError } from '@/components/layout/shell/list-error'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { replayBlock, replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import type { AppStatus, AppTarget, Release } from '@/server/sandbox-app'
import { useSandboxContext } from '../sandbox-context'
import { friendlyTime, SETTINGS_LINK, SettingsCard, SettingsNote } from '../settings-rows'
import { ActorName, appStatusName } from './deployments-list'
import {
  canRedeploy,
  canRollBack,
  commitTitle,
  commitUrl,
  durationWords,
  gatewayWasBusy,
  isCurrent,
  isWorkerRelease,
  kindLabel,
  refWords,
  releaseDuration,
  releaseIsBusy,
  releaseKind,
  releaseSha,
  releaseStatus,
  releaseSteps,
  repoName,
  shortSha,
  type ReleaseStep,
} from './release-model'
import { ReleaseOutput } from './release-output'
import { INFO_BADGE, Status, type StatusName } from './status'
import { useActors, useDeployment, useNow } from './use-deployments'

const META = 'text-brand-main-400'
const ROW = 'border-t border-[var(--es-edge)]'
const ACTION = 'h-7 gap-1.5 px-2.5 text-[13px]'

/** A moment as words, with the exact time on hover. */
function Moment({ value }: { value: string | undefined }) {
  if (!value) return null
  return <time {...replayBlock} dateTime={value} title={new Date(value).toLocaleString()}>{friendlyTime(value)}</time>
}

/** One fact about the release: its name on the left, its value beside it. */
function Fact({ label, children, detail }: { label: string; children: ReactNode; detail?: ReactNode }) {
  return (
    <div className={cn(ROW, 'flex min-h-11 flex-wrap items-baseline gap-x-6 gap-y-1 py-3')}>
      <dt className={cn('w-40 shrink-0 text-[13px]', META)}>{label}</dt>
      <dd className="min-w-0 flex-1 basis-56 break-words text-[13px] text-brand-main-100">
        {children}
        {detail && <div className={cn('mt-0.5 text-xs', META)}>{detail}</div>}
      </dd>
    </div>
  )
}

function Mono({ children }: { children: ReactNode }) {
  return <span className="break-all font-mono text-xs text-brand-main-100" {...replayMask}>{children}</span>
}

function Copy({ value, label }: { value: string; label: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <button
      type="button"
      className={cn(SETTINGS_LINK, 'ml-3')}
      onClick={() => {
        void navigator.clipboard?.writeText(value)
        setCopied(true)
        window.setTimeout(() => setCopied(false), 1500)
      }}
    >
      <span className="sr-only">{label}</span>
      <span aria-hidden>{copied ? 'Copied' : 'Copy'}</span>
    </button>
  )
}

/** A step of the deployment: what it was, when it began, how long it ran and how it ended. */
function StepRow({ step, now }: { step: ReleaseStep; now: number }) {
  const running = step.status === 'in_progress' || step.status === 'queued'
  const started = step.at ? Date.parse(step.at) : NaN
  const ms = step.ms ?? (running && !Number.isNaN(started) ? Math.max(0, now - started) : undefined)
  return (
    <li className={cn(ROW, 'flex min-h-11 items-center gap-4 py-2.5')}>
      <span className={cn('w-40 shrink-0 text-[13px]', step.applies ? 'text-brand-main-100' : META)}>{step.label}</span>
      <span className={cn('min-w-0 flex-1 truncate text-xs', META)}>{step.applies ? <Moment value={step.at} /> : 'Not part of this deployment'}</span>
      <span className={cn('w-16 shrink-0 text-right text-xs tabular-nums', running ? 'text-brand-main-200' : META)}>{ms === undefined || step.name === 'live' ? '' : durationWords(ms)}</span>
      <span className="flex w-28 shrink-0 justify-end">
        <Status name={step.status} className="text-[13px]" />
      </span>
    </li>
  )
}

/** A replica's state, in the one status vocabulary. */
function targetStatus(target: AppTarget): { name: StatusName; label?: string } {
  if (!target.wanted) return { name: 'stale', label: 'Scaled down' }
  if (target.ready) return { name: 'healthy' }
  return target.detail ? { name: 'unhealthy' } : { name: 'starting' }
}

function HealthCard({ app, release, status, worker }: { app: AppStatus; release: Release; status: StatusName; worker: boolean }) {
  const { instances } = useSandboxContext()
  const current = isCurrent(release, app)
  if (worker) {
    const state = appStatusName(app)
    return (
      <SettingsCard id="deployment-health" title="Health">
        {current ? (
          <dl>
            <Fact label="Worker process" detail={state.name === 'unhealthy' ? release.detail || 'The worker is unhealthy.' : undefined}>
              <Status name={state.name === 'live' ? 'healthy' : state.name} className="text-[13px]">{state.label}</Status>
            </Fact>
          </dl>
        ) : (
          <SettingsNote>
            {releaseIsBusy(release)
              ? 'The worker process is checked after it starts.'
              : 'Process health is available for the active worker only.'}
          </SettingsNote>
        )}
      </SettingsCard>
    )
  }
  if (!current) {
    return (
      <SettingsCard id="deployment-health" title="Health">
        <SettingsNote>
          {releaseIsBusy(release)
            ? 'Health is checked once this deployment is ready. The current release keeps serving until then.'
            : status === 'failed'
              ? 'This deployment never served traffic.'
              : 'This release is not serving traffic. Health is checked on the current release only.'}
        </SettingsNote>
      </SettingsCard>
    )
  }
  const state = appStatusName(app, worker)
  const targets = app.targets ?? []
  return (
    <SettingsCard id="deployment-health" title="Health">
      <dl>
        <Fact label="Application" detail={state.name === 'unhealthy' ? release.detail || 'The health check is failing.' : undefined}>
          <Status name={state.name === 'live' ? 'healthy' : state.name} className="text-[13px]">{state.label}</Status>
        </Fact>
        {app.url && (
          <Fact label="Address">
            <a {...replayBlock} href={app.url} target="_blank" rel="noopener noreferrer" className={cn(SETTINGS_LINK, 'break-all text-[13px]')}>
              {app.url}
            </a>
          </Fact>
        )}
        {app.domain && (
          <Fact label="Custom domain">
            <span {...replayMask}>{app.domain}</span>
            <span className={cn('ml-2 text-xs', META)}>{app.domain_verified ? 'DNS verified' : 'DNS verification expired'}</span>
          </Fact>
        )}
        <Fact label="Health check">
          <Mono>{app.health_path || release.health_path || '/'}</Mono>
          <span className={cn('ml-2 text-xs', META)}>on port {app.port ?? release.port}</span>
        </Fact>
      </dl>
      {targets.length > 0 && (
        <ul aria-label="Replicas" className={ROW}>
          {targets.map((target) => {
            const state = targetStatus(target)
            const name = instances.find((item) => item.id === target.id)?.name
            return (
              <li key={target.id} className="flex min-h-11 flex-wrap items-center gap-x-4 gap-y-1 border-b border-[var(--es-edge)] py-2.5 last:border-b-0">
                <span className="flex min-w-0 flex-1 items-baseline gap-2">
                  {name && <span className="truncate text-[13px] text-brand-main-100" {...replayMask}>{name}</span>}
                  <span className={cn('truncate font-mono text-xs', META)} {...replayMask}>{target.id}</span>
                </span>
                {!target.ready && target.wanted && target.detail && <span className="min-w-0 truncate text-xs text-danger">{target.detail}</span>}
                <Status name={state.name} className="text-[13px]">{state.label}</Status>
              </li>
            )
          })}
        </ul>
      )}
    </SettingsCard>
  )
}

export function DeploymentDetail({
  sandboxId,
  releaseId,
  onBack,
  onRedeploy,
  onRollBack,
}: {
  sandboxId: string
  releaseId: string
  onBack: () => void
  onRedeploy: (release: Release) => void
  onRollBack: (release: Release) => void
}) {
  const { app, release, searching, error, refetch, isFetching } = useDeployment(sandboxId, releaseId)
  const { instances } = useSandboxContext()
  const redesign = useHostingRedesign()
  const actorOf = useActors()
  const canEdit = usePermissions().can('resource:edit')
  const now = useNow(!!release && releaseIsBusy(release))

  if (error && (!app || !release)) return <ListError title="Couldn't load this deployment" error={error} onRetry={refetch} retrying={isFetching} />
  if (!app || searching) return <SkelRows count={5} label="Loading deployment" lines={1} meta flush className="es-rule-b" />
  if (!release) {
    return (
      <ListEmpty icon={Search} title="That deployment is not in this sandbox's history" action={<Button variant="outline" onClick={onBack}>All deployments</Button>}>
        It may belong to another sandbox, or the application was unpublished and started again.
      </ListEmpty>
    )
  }

  const status = releaseStatus(release, app)
  const current = isCurrent(release, app)
  const worker = redesign && isWorkerRelease(release, app)
  const kind = releaseKind(release)
  const sha = shortSha(release)
  const url = commitUrl(release)
  const message = (release.commit_message ?? '').trim()
  const body = message.split('\n').slice(1).join('\n').trim()
  const title = commitTitle(release) || (kind === 'github' ? repoName(release.repo) : kind === 'workspace' ? 'Workspace deployment' : `Port ${release.port}`)
  const ref = refWords(release)
  const took = releaseDuration(release, now)
  const steps = releaseSteps(release, app, worker)
  const failed = status === 'failed' || status === 'unhealthy'
  // Where the release was put: this sandbox and the replicas chosen with it.
  const placed = release.machines?.length ? release.machines : release.pool?.length ? [sandboxId, ...release.pool.filter((id) => id !== sandboxId)] : []

  return (
    <div className="min-h-0 flex-1 overflow-auto">
      <div className="max-w-[60rem] space-y-7 p-4 pb-10 md:p-6">
        <header className="flex flex-wrap items-start justify-between gap-x-6 gap-y-4">
          <div className="min-w-0 flex-1 basis-80">
            <div className="flex items-center gap-2">
              <Status pill name={status} />
              {current && <span className={INFO_BADGE}>Current</span>}
              {worker && <span className={INFO_BADGE}>Private worker</span>}
            </div>
            <h1 className="mt-3 break-words font-head text-[22px] font-semibold leading-7 tracking-tight text-brand-main-50" {...replayMask}>
              {title}
            </h1>
            <p className={cn('mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-[13px]', META)}>
              {sha &&
                (url ? (
                  <a {...replayBlock} href={url} target="_blank" rel="noopener noreferrer" className="font-mono text-xs text-brand-main-100 underline decoration-dashed decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50">
                    {sha}
                  </a>
                ) : (
                  <span className="font-mono text-xs text-brand-main-100">{sha}</span>
                ))}
              {sha && ref && <span aria-hidden>·</span>}
              {ref && (
                <span className="inline-flex min-w-0 items-center gap-1">
                  <Iconify.Icon aria-hidden icon="lucide:git-branch" className="size-3.5 shrink-0" />
                  <span className="truncate" {...replayMask}>{ref}</span>
                </span>
              )}
              {(sha || ref) && <span aria-hidden>·</span>}
              <span className="inline-flex items-center gap-1">
                by <ActorName actor={actorOf(release.created_by)} />
              </span>
              <span aria-hidden>·</span>
              <RelativeTime value={release.created_at} />
              {took !== undefined && (
                <>
                  <span aria-hidden>·</span>
                  <span className="tabular-nums">{releaseIsBusy(release) ? `${durationWords(took)} so far` : `took ${durationWords(took)}`}</span>
                </>
              )}
            </p>
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-2">
            {!worker && current && app.published && app.url && (
              <Button asChild variant="outline" className={ACTION}>
                <a {...replayBlock} href={app.url} target="_blank" rel="noopener noreferrer">
                  Visit
                  <Iconify.Icon aria-hidden icon="lucide:arrow-up-right" className="size-3.5" />
                </a>
              </Button>
            )}
            {canEdit && canRollBack(release, app) && (
              <Button variant="outline" className={ACTION} onClick={() => onRollBack(release)}>
                <Iconify.Icon aria-hidden icon="lucide:undo-2" className="size-3.5" />
                Roll back to this release
              </Button>
            )}
            {canEdit && canRedeploy(release) && (
              <Button variant="outline" className={ACTION} onClick={() => onRedeploy(release)}>
                <Iconify.Icon aria-hidden icon="lucide:rotate-cw" className="size-3.5" />
                Redeploy
              </Button>
            )}
          </div>
        </header>

        <SettingsCard id="deployment-build" title="Build">
          <ol aria-label="Steps" className="[&>li:first-child]:border-t-0">
            {steps.map((step) => (
              <StepRow key={step.name} step={step} now={now} />
            ))}
          </ol>
          {release.detail &&
            (gatewayWasBusy(release) ? (
              <div role="status" className={cn(ROW, 'flex flex-wrap items-center gap-x-4 gap-y-2 py-3')}>
                <p className="min-w-0 flex-1 basis-64 text-xs text-brand-main-200">
                  Too many deployments were running on this gateway, so this one did not start. Nothing is wrong with the repository or the commands. Try again in a moment.
                </p>
                {canEdit && canRedeploy(release) && (
                  <Button variant="outline" className={ACTION} onClick={() => onRedeploy(release)}>
                    <Iconify.Icon aria-hidden icon="lucide:rotate-cw" className="size-3.5" />
                    Try again
                  </Button>
                )}
              </div>
            ) : (
              <SettingsNote tone={failed ? 'bad' : undefined}>{release.detail}</SettingsNote>
            ))}
          {kind !== 'running_port' && (
            <dl>
              {(release.build ?? '').trim() && (
                <Fact label="Build command">
                  <Mono>{release.build}</Mono>
                </Fact>
              )}
              {(release.start ?? '').trim() && (
                <Fact label="Start command">
                  <Mono>{release.start}</Mono>
                </Fact>
              )}
            </dl>
          )}
          {kind === 'running_port' ? (
            <SettingsNote>A running port is published as it is. Nothing is checked out, built or restarted.</SettingsNote>
          ) : (
            <ReleaseOutput sandboxId={sandboxId} releaseId={release.id} live={releaseIsBusy(release)} />
          )}
        </SettingsCard>

        <SettingsCard id="deployment-release" title="Release">
          <dl className="[&>div:first-child]:border-t-0">
            <Fact label="Deployment ID">
              <Mono>{release.id}</Mono>
              <Copy value={release.id} label="Copy deployment ID" />
            </Fact>
            <Fact
              label="Source"
              detail={
                kind === 'github'
                  ? release.installation_id
                    ? 'Cloned through the connected GitHub account.'
                    : 'Cloned without a GitHub account, as a public repository. The commit message and author are not read this way.'
                  : undefined
              }
            >
              {kind === 'github' && release.repo ? (
                <a {...replayBlock} href={release.repo} target="_blank" rel="noopener noreferrer" className={cn(SETTINGS_LINK, 'text-[13px]')}>
                  {repoName(release.repo)}
                </a>
              ) : (
                kindLabel(kind)
              )}
            </Fact>
            {ref && (
              <Fact label="Branch, tag or SHA">
                <Mono>{ref}</Mono>
              </Fact>
            )}
            {releaseSha(release) && (
              <Fact
                label="Commit"
                detail={
                  (message || release.commit_author) && (
                    <>
                      {commitTitle(release) && <span className="block text-brand-main-200" {...replayMask}>{commitTitle(release)}</span>}
                      {body && <span className="mt-1 block whitespace-pre-wrap" {...replayMask}>{body}</span>}
                      {release.commit_author && <span className="mt-1 block" {...replayMask}>by {release.commit_author}</span>}
                    </>
                  )
                }
              >
                <Mono>{releaseSha(release)}</Mono>
                <Copy value={releaseSha(release)} label="Copy commit SHA" />
              </Fact>
            )}
            <Fact label="Triggered by">
              <ActorName actor={actorOf(release.created_by)} />
            </Fact>
            <Fact label="Created">
              <Moment value={release.created_at} />
            </Fact>
            {release.live_at && (
              <Fact label="Went live">
                <Moment value={release.live_at} />
              </Fact>
            )}
            {release.finished_at && !current && (
              <Fact label={status === 'failed' ? 'Failed' : status === 'cancelled' ? 'Cancelled' : 'Retired'}>
                <Moment value={release.finished_at} />
              </Fact>
            )}
            {!worker && (
              <Fact label="Port">
                <Mono>{release.port}</Mono>
              </Fact>
            )}
            {!!release.variable_changes?.length && (
              <Fact label="Changed variables">
                <Mono>{release.variable_changes.join(', ')}</Mono>
              </Fact>
            )}
            {!worker && release.health_path && (
              <Fact label="Health check path">
                <Mono>{release.health_path}</Mono>
              </Fact>
            )}
            {!worker && placed.length > 1 && (
              <Fact label="Placed on" detail={`This sandbox and ${placed.length - 1} ${placed.length === 2 ? 'replica' : 'replicas'}, as saved with the release.`}>
                <ul aria-label="Placement" className="space-y-1">
                  {placed.map((id) => {
                    const name = instances.find((item) => item.id === id)?.name
                    return (
                      <li key={id} className="flex min-w-0 items-baseline gap-2">
                        {name && <span className="truncate" {...replayMask}>{name}</span>}
                        <span className={cn('truncate font-mono text-xs', META)} {...replayMask}>{id}</span>
                      </li>
                    )
                  })}
                </ul>
              </Fact>
            )}
            {!worker && kind === 'github' && !!release.minimum && (
              <Fact label="Scaling">
                At least {release.minimum} running
                {release.rpm ? `, one more for every ${release.rpm.toLocaleString()} requests a minute` : ''}
              </Fact>
            )}
          </dl>
        </SettingsCard>

        <HealthCard app={app} release={release} status={status} worker={worker} />
      </div>
    </div>
  )
}
