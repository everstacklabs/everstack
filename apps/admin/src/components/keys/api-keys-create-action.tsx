import { ApiKeysCreateButton } from '@everstack/admin-core'
import { useCanManageApiKeys } from './use-can-manage-api-keys'

/** Top bar Create button; the page owns the dialog it opens. */
export function ApiKeysCreateAction() {
  return useCanManageApiKeys() ? <ApiKeysCreateButton /> : null
}
