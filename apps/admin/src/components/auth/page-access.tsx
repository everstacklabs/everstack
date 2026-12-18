import type { ReactNode } from 'react'
import { DefaultGlobalNotFound, Link, useRouterState } from '@tanstack/react-router'
import { useDeploymentsNav, useDeploymentsPages, useHostingRedesign } from '@/lib/hosting-redesign'
import { useDeploymentsAwaited } from '@/hooks/use-deployments-awaited'
import { canViewPath, useMyAccess } from '@/hooks/auth/use-my-access'

// Check the matched route before rendering the outlet. A hidden route
// must not mount its queries or show a role notice for a page that is absent.
export function PageAccess({ pathname, children }: { pathname: string; children: ReactNode }) {
  const { data } = useMyAccess()
  const hosting = useHostingRedesign()
  // While its answer is awaited, /deployments is still the entry page.
  const awaited = useDeploymentsAwaited()
  const deployments = useDeploymentsNav() || awaited
  const pages = useDeploymentsPages()
  const hostingRoute = useRouterState({
    select: (s) => s.matches.find((match) => /^\/hosting(?:\/|$)/.test(match.routeId))?.routeId,
  })
  if (hostingRoute && !hosting) return <DefaultGlobalNotFound />
  if (canViewPath(data, pathname, deployments, pages)) return children
  // A role notice would reveal the gated Usage route before its own
  // capability and read checks can run.
  if (hostingRoute === '/hosting/$project/usage') return <DefaultGlobalNotFound />
  return (
    <p role="alert">
      Your role cannot view this page. <Link to="/">Return home</Link>
    </p>
  )
}
