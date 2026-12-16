import { useQuery } from '@tanstack/react-query'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { allows, hostingPolicy } from '@/server/hosting-policy'
import { useDatabasesEnabled } from '@/components/deployments/sandbox/deployments/use-databases'
import { useMyAccess, type MyAccess } from '@/hooks/auth/use-my-access'
import { usePermissions, type OrgPermissions } from '@/hooks/auth/use-permissions'
import { useHostingCapabilities } from '@/hooks/sites/use-sites'
import { useProjectCapabilities } from './use-projects'

export function hostingAccess(access: MyAccess | undefined, can: OrgPermissions['can']) {
  const allowed = (permission: string) =>
    !!access && !access.unavailable && (!access.enforced || access.permissions.includes(permission))
  const sandboxes = allowed('sandboxes.view') && allowed('sandboxes.read')
  const sites = allowed('sites.view') && allowed('sites.read')
  const agents = allowed('agents.view') && allowed('agents.read')
  const storage = allowed('storage.view') && allowed('storage.read')
  const readable = sandboxes || sites || agents || storage
  const write = sandboxes && allowed('sandboxes.write')
  return {
    sandboxes, sites, agents, storage,
    issues: readable && allowed('issues.view') && allowed('issues.read'),
    workspace: readable && allowed('members.read'),
    create: write && can('resource:create'),
    remove: sandboxes && allowed('sandboxes.delete') && can('resource:delete'),
    deploy: write && can('resource:edit'),
    publish: sites && allowed('sites.write') && can('resource:edit'),
  }
}

export function useHostingAccess(watch = false) {
  const permissions = usePermissions()
  const query = useMyAccess()
  const access = hostingAccess(query.isSuccess ? query.data : undefined, permissions.can)
  const databases = useDatabasesEnabled(access.sandboxes, { watch })
  const sites = useHostingCapabilities(access.sites)
  const key = useHostingKey()
  const caps = useProjectCapabilities(access.deploy)
  const policy = useQuery({
    queryKey: ['hosting-policy', ...key, caps.data],
    queryFn: ({ signal }) => hostingPolicy(signal, caps.data),
    enabled: access.deploy && caps.isSuccess,
    retry: false,
    gcTime: 0,
    refetchInterval: 30_000,
  })
  const grants = access.deploy && caps.isSuccess && policy.isSuccess ? policy.data : undefined
  return {
    query, access, databases, sites, policy: caps.isSuccess ? policy : caps,
    editApp: (id: string) => allows(grants, 'machine', id),
    editDatabase: (id: string) => allows(grants, 'database', id),
    remove: access.remove && grants?.remove === true,
    showDatabases: access.sandboxes && databases.isSuccess && databases.data,
    showSites: access.sites && sites.isSuccess && sites.data.hostingEnabled,
  }
}
