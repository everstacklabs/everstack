import type { ActionGroup } from '@/components/layout/topbar/types'

// The page draws its own controls at the end of the product tabs (search,
// Create API key): see routes/vault/api-keys/index.tsx.
export const VaultApiKeysActions: ActionGroup[] = [
  {
    title: 'API Keys',
  },
]
