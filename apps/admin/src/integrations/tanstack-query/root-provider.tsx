import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createConnectTransport, connectQuery } from '@everstack/client'

export function getContext() {
  const queryClient = new QueryClient()
  return {
    queryClient,
  }
}

export function Provider({
  children,
  queryClient,
}: {
  children: React.ReactNode
  queryClient: QueryClient
}) {
  const env = (
    (typeof import.meta !== 'undefined'
      ? (import.meta as unknown as { env?: Record<string, string | undefined> }).env
      : undefined) ?? {}
  ) as Record<string, string | undefined>

  // Force client-side API URL detection
  const getBaseUrl = () => {
    if (env.VITE_API_BASE_URL) {
      return env.VITE_API_BASE_URL;
    }


    console.warn('[TanStack Provider] Window not available, using localhost fallback');
    return 'http://localhost:8089';
  };

  const baseUrl = `${getBaseUrl()}${env.VITE_CONNECT_BASE_PATH ?? ''}`
  const apiKey = env.VITE_API_KEY

  const transport = createConnectTransport({
    baseUrl,
    useBinaryFormat: true,
    // Include credentials (cookies) for session-based auth
    fetch: (input, init) => fetch(input, { ...init, credentials: 'include' }),
    interceptors: [
      // Only add API key if explicitly provided (not needed for same-origin requests)
      (next: (req: any) => Promise<any>) => async (req: any) => {
        if (apiKey) {
          req.header.set('x-mf-api-key', apiKey)
          console.log('[Transport] Using explicit API key')
        } else {
          console.log('[Transport] No API key - relying on same-origin bypass')
        }
        return next(req)
      },
    ],
  })

  return (
    <connectQuery.TransportProvider transport={transport}>
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    </connectQuery.TransportProvider>
  )
}
