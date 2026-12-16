import { Link } from '@tanstack/react-router'
import type { ProjectHint } from '@/components/layout/shell/hosting-scope'
import { replayBlock } from '@/lib/replay-privacy'
import type { Environment } from '@/server/hosting-projects'
import { releaseNumber, type AppDetail } from './app-detail'
import { resourceId } from './hosting-search'
import type { ProjectService } from './project-navigation'
import { excerpt } from './release-summary'
import { usePushSettings } from './use-push-settings'

const actions = new Map(Object.entries({
  enabled: 'Automatic deployments enabled', disabled: 'Automatic deployments disabled', revoked: 'Approval revoked',
  waiting: 'Waiting to deploy', admitted: 'Queued', attempt: 'Deploying', retry: 'Waiting to retry',
  blocked: 'Deployment blocked', resumed: 'Checks resumed', served: 'Live', already_live: 'Already live',
  superseded: 'Superseded', branch_deleted: 'Branch deleted', failed: 'Deployment failed',
  release_served: 'Release went live', variable_changed: 'Variable updated', database_linked: 'Database linked',
  database_unlinked: 'Database unlinked', placed: 'Resource added', removed: 'Resource removed',
}))

const reasons = new Map(Object.entries({
  checkout_busy: 'Waiting for a checkout slot', compute_paused: 'Compute is paused', billing_required: 'Billing required',
  policy_unavailable: 'Couldn’t verify access', github_unavailable: 'GitHub unavailable',
  binding_unavailable: 'Review repository access', private_repo_denied: 'Private repositories aren’t included in this plan',
  settings_changed: 'Review the updated app settings', push_superseded: 'The branch moved', push_run_missing: 'Run unavailable',
  approval_revoked: 'Approval ended', port_busy: 'The second port is in use', retry_exhausted: 'Retry limit reached',
  checkout_failed: 'Checkout failed', build_failed: 'Build failed', start_failed: 'Start failed', unhealthy: 'Health check failed',
  sha_mismatch: 'Unexpected checkout commit',
}))

export function pushDescription(action: string, reason?: string, attempt?: number) {
  return [actions.get(action) ?? 'Production updated', attempt ? 'Attempt ' + attempt : '', reason && reasons.get(reason)]
    .filter(Boolean).join(' · ')
}

export function PushOutcomes({ detail, service }: { detail: AppDetail; service?: ProjectService }) {
  const { enabled, settings, query } = usePushSettings(detail, service)
  if (!enabled) return null
  if (query.isError) return (
    <div className="hd-meta flex items-center gap-3 py-3" role="alert">
      Couldn’t check push deployments.
      <button type="button" className="hosting-control" onClick={() => void query.refetch()}>Try again</button>
    </div>
  )
  if (!settings?.events?.length) return null
  // The newest transition is first. A retry or promotion updates one run.
  const seen = new Set<string>()
  const runs = settings.events.filter(({ run_id }) => {
    if (!run_id || seen.has(run_id)) return false
    seen.add(run_id)
    return true
  }).slice(0, 4)
  const latest = settings.events[0]
  return (
    <section aria-label="Push deployments" className="mb-5 text-[13px]" {...replayBlock}>
      <div className="flex flex-wrap items-center justify-between gap-1 py-2">
        <h3 className="font-medium text-brand-main-50">Push deployments</h3>
        <span className="hd-meta">Serving release {releaseNumber(settings.active_release_id)}</span>
      </div>
      {!latest.run_id && <p className="hd-meta mb-1" role="status">{pushDescription(latest.transition, latest.reason)}</p>}
      {!!runs.length && <ol aria-label="GitHub deployments">
        {runs.map((item) => (
          <li key={item.run_id} className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-[var(--es-edge)] py-2">
            <code className="min-w-0 break-all text-xs">{[excerpt(item.branch), item.sha?.slice(0, 8)].filter(Boolean).join(' · ')}</code>
            <span className="hd-meta">{pushDescription(item.transition, item.reason, item.attempt)}</span>
            {item.release_id && resourceId(item.release_id) && detail.history.releases.some((r) => r.id === item.release_id) &&
              <Link to="/hosting/apps/$sandboxId/releases/$releaseId" state
                params={{ sandboxId: detail.node.id, releaseId: item.release_id }} className="hd-link ml-auto">Details and logs</Link>}
          </li>
        ))}
      </ol>}
    </section>
  )
}

export function ProductionActivity({ events, project, components }: {
  events: NonNullable<Environment['activity']>; project: ProjectHint; components: Environment['components']
}) {
  return (
    <section className="mt-8" aria-label="Production activity" {...replayBlock}>
      <h2 className="mb-2 text-sm font-medium text-brand-main-50">Production activity</h2>
      <ol>
        {events.map((item) => (
          <li key={item.id} className="flex flex-wrap items-center gap-3 border-t border-[var(--es-edge)] py-3 text-[13px]">
            <div className="min-w-48 flex-1">
              <span className="break-words text-brand-main-100">{item.component_name} · {pushDescription(item.action.replace(/^push_/, ''), item.reason, item.attempt)}</span>
              <div className="mt-0.5 break-all text-xs text-[var(--hosting-meta)]">
                {[item.actor_name, excerpt(item.branch), item.sha?.slice(0, 8)].filter(Boolean).join(' · ')}
                {' · '}<time dateTime={item.occurred_at}>{new Date(item.occurred_at).toLocaleString()}</time>
              </div>
            </div>
            {item.sandbox_id && item.release_id && components.some((component) => component.placement === 'placed' &&
              component.sandbox_id === item.sandbox_id && (!item.component_id || component.id === item.component_id)) &&
              <Link className="hosting-control" state={{ hostingProject: project }}
                to="/hosting/apps/$sandboxId/releases/$releaseId" params={{ sandboxId: item.sandbox_id, releaseId: item.release_id }}>
                Details
              </Link>}
          </li>
        ))}
      </ol>
    </section>
  )
}
