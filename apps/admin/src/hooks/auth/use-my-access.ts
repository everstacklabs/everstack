import { useQuery } from '@tanstack/react-query'
import { getActiveOrgId, activeOrgHeaders } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { pageResource } from '@/lib/page-resource'

/**
 * The signed-in person's role permissions on this instance, loaded once per
 * session. A display hint only: it hides navigation the role cannot use.
 * Every data request is still checked on the server, so nothing here is a
 * security boundary and nothing waits on it.
 */
export type MyAccess = { enforced: boolean; permissions: string[]; unavailable?: boolean }

export const myAccessKey = ['access', 'me'] as const

async function fetchMyAccess(): Promise<MyAccess> {
  const response = await fetch('/api/access/me', { headers: activeOrgHeaders(), credentials: 'same-origin', cache: 'no-store' })
  if (!response.ok) return { enforced: false, permissions: [], unavailable: true }
  const body = (await response.json()) as Partial<MyAccess>
  return { enforced: body.enforced === true, permissions: body.permissions ?? [] }
}

export function useMyAccess() {
  return useQuery({
    queryKey: [...myAccessKey, getApiBaseUrl(), getActiveOrgId()],
    queryFn: fetchMyAccess,
    staleTime: 5 * 60_000,
    retry: false,
  })
}

/**
 * True unless the instance enforces role permissions and the person's role
 * lacks view on the page's resource. Unknown, loading and failed all show
 * the page, so navigation never waits on this.
 */
export function canViewPath(access: MyAccess | undefined, pathname: string, deployments = false, pages = false): boolean {
  if (!access?.enforced) return true
  const resource = pageResource(pathname, deployments, pages)
  if (resource === null || resource === 'unclassified') return true
  if (resource === 'hosting') {
    return ['sandboxes', 'sites', 'agents', 'storage'].some((key) => access.permissions.includes(`${key}.view`))
  }
  return access.permissions.includes(`${resource}.view`)
}
