import { z } from 'zod'
import { getApiBaseUrl } from '@/lib/api-url'
import { hostingRequest } from './hosting-policy'
import { ProjectError } from './hosting-projects'

const numericId = z.string().regex(/^[1-9]\d*$/)
const id = z.string().min(1)
const settings = z.object({
  enabled: z.boolean(), can_edit: z.boolean(), revision: z.number().int().nonnegative().safe(),
  instance_id: id, app_name: id, project_name: id, project_id: id, environment_id: id, placement_id: id,
  active_release_id: id, settings_digest: z.string().regex(/^[a-f0-9]{64}$/),
  installation_id: numericId.optional(), repository_id: numericId.optional(), full_name: id, branch: z.string(),
  port: z.number().int(), other_port: z.number().int(), build: z.string(), start: id,
  variable_names: z.array(id).optional(), service_ids: z.array(id).optional(),
  enabled_by: id.optional(), enabled_at: id.optional(), disabled_at: id.optional(),
  events: z.array(z.object({
    at: id, transition: id, run_id: id.optional(), release_id: id.optional(), branch: id.optional(),
    sha: z.string().regex(/^[a-f0-9]{40}$/).optional(), reason: id.optional(), attempt: z.number().int().optional(),
  })).max(20).optional(),
})
export type PushSettings = z.infer<typeof settings>
export type Approval = { installation: string; repository: string; branch: string; port: number }

function url(id: string) {
  return getApiBaseUrl() + '/v1/hosting/apps/' + encodeURIComponent(id) + '/push-deploy'
}

function problem(status: number) {
}

export async function readPushDeploy(id: string, signal: AbortSignal): Promise<PushSettings | null> {
  const request = hostingRequest(signal)
  const response = await fetch(url(id), request)
  if (response.status === 404) return null
  if (!response.ok) throw problem(response.status)
  const result = settings.safeParse(await response.json().catch(() => null))
  request.signal.throwIfAborted()
  if (!result.success) throw problem(0)
  return result.data
}

// Serialize exactly the reviewed inputs. Never forward the settings object,
// returned actor, instance identity or command text to the write endpoint.
export async function changePushDeploy(id: string, reviewed: PushSettings, approval: Approval | null, signal: AbortSignal) {
  const request = hostingRequest(signal)
  const body = approval ? {
    enabled: true, expected_revision: reviewed.revision, placement_id: reviewed.placement_id,
    expected_active_release_id: reviewed.active_release_id, settings_digest: reviewed.settings_digest,
    installation_id: approval.installation, repository_id: approval.repository, branch: approval.branch,
    port: reviewed.port, other_port: approval.port, confirm_production: true,
  } : { enabled: false, expected_revision: reviewed.revision }
  const response = await fetch(url(id), {
    ...request, method: 'PUT', headers: { ...request.headers, 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  })
  if (!response.ok) throw problem(response.status)
  const result = z.object({ enabled: z.boolean(), revision: z.number().int() }).safeParse(await response.json().catch(() => null))
  request.signal.throwIfAborted()
  if (!result.success || result.data.enabled !== body.enabled || result.data.revision !== reviewed.revision + 1) throw problem(0)
}
