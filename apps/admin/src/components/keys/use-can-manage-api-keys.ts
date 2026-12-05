import { usePermissions } from '@/hooks/auth/use-permissions'
import { isCloudManaged } from '@/lib/cloud-mode'

/** Admins manage keys; an unmanaged self-hosted install has no roles. */
export function useCanManageApiKeys() {
  const permissions = usePermissions()
  return (
    !permissions.isLoading &&
    (permissions.isAtLeast('admin') || (!isCloudManaged() && !permissions.role))
  )
}
