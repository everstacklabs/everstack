import { getApiBaseUrl } from '@/lib/api-url'
import { createServerTransport } from '@/server'

// A gateway can change without a page reload. Resolve it when the read
// starts so a new query key cannot receive data from the old instance.
export function instanceTransport() {
  const path = import.meta.env.VITE_CONNECT_BASE_PATH ?? ''
  return createServerTransport(undefined, { baseUrl: getApiBaseUrl() + path })
}
