import { useDatabasesEnabled } from '@/components/deployments/sandbox/deployments/use-databases'
import { useMyAccess, type MyAccess } from '@/hooks/auth/use-my-access'
import { usePermissions, type OrgPermissions } from '@/hooks/auth/use-permissions'
import { useHostingCapabilities } from '@/hooks/sites/use-sites'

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
    deploy: write && can('resource:edit'),
    publish: sites && allowed('sites.write') && can('resource:edit'),
  }
}

export function useHostingAccess() {
  const permissions = usePermissions()
  const query = useMyAccess()
  const access = hostingAccess(query.isSuccess ? query.data : undefined, permissions.can)
  const databases = useDatabasesEnabled(access.sandboxes)
  const sites = useHostingCapabilities(access.sites)
  return {
    query, access, databases, sites,
    showDatabases: access.sandboxes && databases.isSuccess && databases.data,
    showSites: access.sites && sites.isSuccess && sites.data.hostingEnabled,
  }
}
