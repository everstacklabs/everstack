import type { ReactNode } from 'react'
import { DefaultGlobalNotFound, Link, useRouterState } from '@tanstack/react-router'
import { useHostingRedesign } from '@/lib/hosting-redesign'
import { canViewPath, useMyAccess } from '@/hooks/auth/use-my-access'

// Check the matched route before rendering the outlet. A hidden route
// must not mount its queries or show a role notice for a page that is absent.
export function PageAccess({ pathname, children }: { pathname: string; children: ReactNode }) {
  const { data } = useMyAccess()
  const hosting = useHostingRedesign()
  const hostingRoute = useRouterState({
    select: (s) => s.matches.some((match) => /^\/hosting(?:\/|$)/.test(match.routeId)),
  })
  if (hostingRoute && !hosting) return <DefaultGlobalNotFound />
  if (canViewPath(data, pathname)) return children
  return (
    <p role="alert">
      Your role cannot view this page. <Link to="/">Return home</Link>
    </p>
  )
}
