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

  const baseUrl = `${env.VITE_API_BASE_URL ?? 'http://localhost:8089'}${env.VITE_CONNECT_BASE_PATH ?? ''}`
  const apiKey = env.VITE_API_KEY

  const transport = createConnectTransport({
    baseUrl,
    useBinaryFormat: true,
    interceptors: [
      (next) => async (req) => {
        if (apiKey) req.header.set('x-mf-api-key', apiKey)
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
