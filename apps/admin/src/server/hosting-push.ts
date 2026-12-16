import { z } from 'zod'
import { getActiveOrgId } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { gitHubId } from './github'
import { hostingRequest } from './hosting-policy'
import { ProjectError } from './hosting-projects'

const id = z.string().min(1)
const decimal = z.string().refine((value) => !!gitHubId(value))
const revision = z.number().int().nonnegative().safe()
const settings = z.object({
  instance_id: id, project_id: id, environment_id: id, placement_id: id,
  project_name: id, app_name: id, active_release_id: id, settings_digest: z.string().regex(/^[a-f0-9]{64}$/),
  enabled: z.boolean(), can_edit: z.boolean(), revision,
  installation_id: decimal.optional(), repository_id: decimal.optional(),
  full_name: z.string().regex(/^[\w.-]+\/[\w.-]+$/), branch: z.string(),
  build: z.string(), start: id, port: z.number().int(), other_port: z.number().int(),
  variable_names: z.array(id).optional(), service_ids: z.array(id).optional(),
  enabled_by: id.optional(), enabled_at: id.optional(), disabled_at: id.optional(),
  events: z.array(z.object({
    at: id, transition: id, reason: id.optional(), branch: id.optional(),
    run_id: id.optional(), release_id: id.optional(), attempt: z.number().int().positive().safe().optional(),
    sha: z.string().regex(/^[a-f0-9]{40}$/).optional(),
  })).max(20).optional(),
})

export type PushSettings = z.infer<typeof settings>
export type PushTarget = {
  gateway: string; organization: string | null; sandbox: string; instance?: string
  project?: string; environment?: string; active: string
}
export type PushApproval = {
  installation_id: string; repository_id: string; branch: string; other_port: number; confirm_production: true
}

function problem(status: number) {
  switch (status) {
    case 400: return new ProjectError('Check the repository, branch and ports, then try again.')
    case 403: return new ProjectError('You’re not allowed to change push deployments for this app.', 'denied')
    case 404: return new ProjectError('The app or Production placement is no longer available.', 'missing')
    case 409: return new ProjectError('Push settings changed. Review them again.', 'changed')
    case 503: return new ProjectError("Can't check access right now, try again.")
    default: return new ProjectError('Couldn’t check push settings. Try again.', 'unknown')
  }
}

type PushChange = { expected_revision: number } & (
  | { enabled: false }
  | (PushApproval & { enabled: true; placement_id: string; expected_active_release_id: string; settings_digest: string; port: number })
)

async function pushRequest(target: PushTarget, signal: AbortSignal, change?: PushChange) {
  const check = (scope: AbortSignal) => {
    scope.throwIfAborted()
    if (target.gateway !== getApiBaseUrl() || target.organization !== getActiveOrgId()) throw problem(403)
  }
  check(signal)
  // The raw handler can spend up to 25 seconds checking access to GitHub.
  const request = hostingRequest(signal, 30_000)
  const path = '/v1/hosting/apps/' + encodeURIComponent(target.sandbox) + '/push-deploy'
  const response = await fetch(target.gateway + path, change ? {
    ...request, method: 'PUT', headers: { ...request.headers, 'Content-Type': 'application/json' },
    body: JSON.stringify(change),
  } : request)
  check(request.signal)
  if (response.status === 404 && !change) return null
  if (!response.ok) throw problem(response.status)
  const body = await response.json().catch(() => null)
  check(request.signal)
  if (change && (body?.enabled !== change.enabled || body?.revision !== change.expected_revision + 1)) throw problem(409)
  // Withdrawal can succeed after a release disappears. There is then no
  // serving configuration to display. Ask the caller to reload the app.
  if (change?.enabled === false && body.instance_id === '') return null
  const parsed = settings.safeParse(body)
  if (!parsed.success) throw problem(0)
  const data = parsed.data
  if ((target.instance && data.instance_id !== target.instance) || data.active_release_id !== target.active ||
      (target.project && data.project_id !== target.project) || (target.environment && data.environment_id !== target.environment)) {
    throw problem(409)
  }
  if (change?.enabled && (data.placement_id !== change.placement_id || data.settings_digest !== change.settings_digest ||
      data.installation_id !== change.installation_id || data.repository_id !== change.repository_id || data.branch !== change.branch ||
      data.port !== change.port || data.other_port !== change.other_port)) throw problem(409)
  return data
}

export function readPushSettings(target: PushTarget, signal: AbortSignal) {
  return pushRequest(target, signal)
}

export function savePushSettings(target: PushTarget, signal: AbortSignal, reviewed: PushSettings, approval?: PushApproval) {
  // A standalone app can show release outcomes. Only the verified project
  // Settings page can approve or withdraw a rule.
  if (!reviewed.can_edit || target.project !== reviewed.project_id || target.environment !== reviewed.environment_id ||
      (target.instance && target.instance !== reviewed.instance_id) || target.active !== reviewed.active_release_id) throw problem(403)
  const expected_revision = reviewed.revision
  // Disabling must work without repository access or a new approval.
  const change: PushChange = approval ? {
    enabled: true, expected_revision, placement_id: reviewed.placement_id,
    expected_active_release_id: reviewed.active_release_id, settings_digest: reviewed.settings_digest,
    installation_id: approval.installation_id, repository_id: approval.repository_id,
    branch: approval.branch, port: reviewed.port, other_port: approval.other_port,
    confirm_production: approval.confirm_production,
  } : { enabled: false, expected_revision }
  return pushRequest(target, signal, change)
}
