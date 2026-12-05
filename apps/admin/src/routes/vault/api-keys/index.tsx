import { createFileRoute } from '@tanstack/react-router'
import { ApiKeysPage } from '@everstack/admin-core'
import { apiKeysClient } from '@/server/api-keys'
import { useCanManageApiKeys } from '@/components/keys'
export const Route = createFileRoute('/vault/api-keys/')({ component: Vault })
function Vault() {
  const canManage = useCanManageApiKeys()
  return <ApiKeysPage client={apiKeysClient} canManage={canManage} />
}
