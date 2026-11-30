import { createFileRoute } from '@tanstack/react-router'
import { ApiKeysPage } from '@everstack/admin-core'
import { apiKeysClient } from '@/server/api-keys'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { isCloudManaged } from '@/lib/cloud-mode'
export const Route = createFileRoute('/vault/api-keys/')({ component: Vault })
function Vault() {
  const permissions = usePermissions()
  const canManage =
    !permissions.isLoading &&
    (permissions.isAtLeast('admin') || (!isCloudManaged() && !permissions.role))
  return <ApiKeysPage client={apiKeysClient} canManage={canManage} />
}
