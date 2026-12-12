import { ListError } from '@/components/layout/shell/list-error'
import { createFileRoute } from '@tanstack/react-router'
import { ApiKeysPage } from '@everstack/admin-core'
import { apiKeysClient } from '@/server/api-keys'
import { ApiKeysToolbar, useCanManageApiKeys } from '@/components/keys'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'

export const Route = createFileRoute('/vault/api-keys/')({ component: Vault })

function Vault() {
  const canManage = useCanManageApiKeys()
  return (
    <>
      {/* One list and no views: its controls sit at the end of the product tabs. */}
      <PageTabsTrailing>
        <ApiKeysToolbar canManage={canManage} />
      </PageTabsTrailing>
      <ApiKeysPage
        client={apiKeysClient}
        canManage={canManage}
        renderLoadError={(state) => <ListError title="Couldn't load API keys" {...state} />}
      />
    </>
  )
}
