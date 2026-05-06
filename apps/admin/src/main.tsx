import { StrictMode } from 'react'
import ReactDOM from 'react-dom/client'
import { RouterProvider, createRouter } from '@tanstack/react-router'

import * as TanStackQueryProvider from './integrations/tanstack-query/root-provider.tsx'
import { initPostHog, capturePageview } from './lib/posthog'

// Import the generated route tree
import { routeTree } from './routeTree.gen'
import '@everstack/ui/styles.css';
import './styles/styles.css';

import reportWebVitals from './reportWebVitals.ts'

// Create a new router instance

const TanStackQueryProviderContext = TanStackQueryProvider.getContext()
const router = createRouter({
  routeTree,
  context: {
    ...TanStackQueryProviderContext,
  },
  defaultPreload: 'intent',
  scrollRestoration: true,
  defaultStructuralSharing: true,
  defaultPreloadStaleTime: 0,
  stringifySearch: (search) => {
    const params = new URLSearchParams()
    Object.entries(search as Record<string, unknown>).forEach(([key, value]) => {
      if (value === undefined || value === null) return
      // Avoid JSON stringifying primitives; use plain strings instead
      params.set(key, String(value))
    })
    const qs = params.toString()
    return qs ? `?${qs}` : ''
  },
  parseSearch: (search) => {
    const params = new URLSearchParams(search as string)
    const obj: Record<string, string> = {}
    params.forEach((value, key) => {
      obj[key] = value
    })
    return obj
  },
})

initPostHog()
router.subscribe('onResolved', ({ toLocation }) => {
  capturePageview(toLocation.href)
})

// Handle trailing slash redirects on the client side
if (typeof window !== 'undefined') {
  const currentPath = window.location.pathname;
  if (currentPath.endsWith('/') && currentPath !== '/') {
    const newPath = currentPath.slice(0, -1);
    window.history.replaceState(null, '', newPath + window.location.search);
    window.location.reload();
  }
}

// Register the router instance for type safety
declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router
  }
}

// Render the app
const rootElement = document.getElementById('app')
if (rootElement && !rootElement.innerHTML) {
  const root = ReactDOM.createRoot(rootElement)
  root.render(
    <StrictMode>
      <TanStackQueryProvider.Provider {...TanStackQueryProviderContext}>
        <RouterProvider router={router} />
      </TanStackQueryProvider.Provider>
    </StrictMode>,
  )
}

// If you want to start measuring performance in your app, pass a function
// to log results (for example: reportWebVitals(console.log))
// or send to an analytics endpoint. Learn more: https://bit.ly/CRA-vitals
reportWebVitals()
