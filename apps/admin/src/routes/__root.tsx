import { TanStackRouterDevtoolsPanel } from '@tanstack/react-router-devtools'
import { TanstackDevtools } from '@tanstack/react-devtools'
import type { QueryClient } from '@tanstack/react-query'
import { MainLayout } from '@/components/layout/main-layout'
import { Toaster } from '@everstack/ui/components'
import { ReactQueryDevtoolsPanel } from '@tanstack/react-query-devtools'
import { LayoutProvider, ApiProvider } from '@everstack/admin-core'
import { FeatureProvider } from '@/hooks/use-features'
import { useLicenseStatus } from '@/hooks/license/use-license-status'

interface MyRouterContext {
  queryClient: QueryClient
}

export const Route = createRootRouteWithContext<MyRouterContext>()({
  component: RootComponent,
})

function RootComponent() {
  // For Community Edition, the API is served from the same origin
  const apiBaseUrl = typeof window !== 'undefined' ? window.location.origin : ''
  const { data } = useLicenseStatus()
}
