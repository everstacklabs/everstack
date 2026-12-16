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
  project_name: id, app_name: id, active_release_id: id, settings_digest: id,
  enabled: z.boolean(), can_edit: z.boolean(), revision,
  installation_id: decimal.optional(), repository_id: decimal.optional(),
  full_name: z.string().regex(/^[\w.-]+\/[\w.-]+$/), branch: z.string(),
  build: z.string(), start: id, port: z.number().int(), other_port: z.number().int(),
  variable_names: z.array(id).optional(), service_ids: z.array(id).optional(),
  enabled_by: id.optional(), enabled_at: id.optional(), disabled_at: id.optional(),
  events: z.array(z.object({
    at: id, transition: id, reason: id.optional(), sha: id.optional(), branch: id.optional(),
  })).optional(),
})

export type PushSettings = z.infer<typeof settings>
export type PushTarget = {
  gateway: string; organization: string | null; sandbox: string; instance?: string
  project: string; environment: string; active: string
}
export type PushApproval = {
  installation_id: string; repository_id: string; branch: string; other_port: number; confirm_production: true
}

function problem(status: number) {
  switch (status) {
    case 400: return new ProjectError('Check the repository, branch and ports, then try again.')
    case 403: return new ProjectError('You’re not allowed to change push deployments for this app.', 'denied')
    case 409: return new ProjectError('Push settings changed. Review them again.', 'changed')
    case 503: return new ProjectError("Can't check access right now, try again.")
    default: return new ProjectError('Couldn’t check push settings. Try again.', 'unknown')
  }
}

async function pushRequest(target: PushTarget, signal: AbortSignal, change?: { enabled: boolean; expected_revision: number }) {
  signal.throwIfAborted()
  if (target.gateway !== getApiBaseUrl() || target.organization !== getActiveOrgId()) throw problem(403)
  // The raw handler can spend up to 25 seconds checking access to GitHub.
  const request = hostingRequest(signal, 30_000)
  const path = '/v1/hosting/apps/' + encodeURIComponent(target.sandbox) + '/push-deploy'
  const response = await fetch(target.gateway + path, change ? {
    ...request, method: 'PUT', headers: { ...request.headers, 'Content-Type': 'application/json' },
    body: JSON.stringify(change),
  } : request)
  request.signal.throwIfAborted()
  if (response.status === 404) return null
  if (!response.ok) throw problem(response.status)
  const body = await response.json()
  request.signal.throwIfAborted()
  // Withdrawal can succeed after a release disappears. There is then no
  // serving configuration to display. Ask the caller to reload the app.
  if (change?.enabled === false && body?.enabled === false && body.instance_id === '' &&
      body.revision > change.expected_revision) return null
  const parsed = settings.safeParse(body)
  if (!parsed.success) throw problem(0)
  const data = parsed.data
  if ((target.instance && data.instance_id !== target.instance) || data.project_id !== target.project ||
      data.environment_id !== target.environment || data.active_release_id !== target.active) throw problem(409)
  return data
}

export function readPushSettings(target: PushTarget, signal: AbortSignal) {
  return pushRequest(target, signal)
}

export function savePushSettings(target: PushTarget, signal: AbortSignal, reviewed: PushSettings, approval?: PushApproval) {
  const expected_revision = reviewed.revision
  // Disabling must work without repository access or a new approval.
  const change = approval ? {
    enabled: true, expected_revision, placement_id: reviewed.placement_id,
    expected_active_release_id: reviewed.active_release_id, settings_digest: reviewed.settings_digest,
    installation_id: approval.installation_id, repository_id: approval.repository_id,
    branch: approval.branch, port: reviewed.port, other_port: approval.other_port,
    confirm_production: approval.confirm_production,
  } : { enabled: false, expected_revision }
  return pushRequest(target, signal, change)
}
