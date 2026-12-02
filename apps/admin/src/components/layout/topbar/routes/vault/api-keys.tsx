import { ApiKeysSearch } from '@everstack/admin-core'
import { ApiKeysCreateAction } from '@/components/keys'
import type { ActionGroup } from '@/components/layout/topbar/types'

// The shared page reads search and Create through admin-core's top bar store.
export const VaultApiKeysActions: ActionGroup[] = [
  {
    title: 'API Keys',
    actions: [
      {
        type: 'custom',
        key: 'search-api-keys',
        label: 'Search',
        component: ApiKeysSearch,
      },
      {
        type: 'custom',
        key: 'create-api-key',
        label: 'Create API key',
        component: ApiKeysCreateAction,
      },
    ],
  },
]
