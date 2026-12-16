import { Link } from '@tanstack/react-router'
import { replayBlock } from '@/lib/replay-privacy'
import type { Environment } from '@/server/hosting-projects'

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

export function ProductionActivity({ events }: { events: NonNullable<Environment['activity']> }) {
  return (
    <section className="mt-8" aria-label="Production activity" {...replayBlock}>
      <h2 className="mb-2 text-sm font-medium text-brand-main-50">Production activity</h2>
      <ol>
        {events.map((item) => (
          <li key={item.id} className="flex flex-wrap items-center gap-3 border-t border-[var(--es-edge)] py-3 text-[13px]">
            <div className="min-w-48 flex-1">
              <span className="break-words text-brand-main-100">{item.component_name} · {pushDescription(item.action.replace(/^push_/, ''), item.reason, item.attempt)}</span>
              <div className="mt-0.5 break-all text-xs text-[var(--hosting-meta)]">
                {[item.actor_name, item.branch, item.sha].filter(Boolean).join(' · ')}
                {' · '}<time dateTime={item.occurred_at}>{new Date(item.occurred_at).toLocaleString()}</time>
              </div>
            </div>
            {item.sandbox_id && item.release_id && <Link className="hosting-control" state
              to="/hosting/apps/$sandboxId/releases/$releaseId" params={{ sandboxId: item.sandbox_id, releaseId: item.release_id }}>
              Details
            </Link>}
          </li>
        ))}
      </ol>
    </section>
  )
}
