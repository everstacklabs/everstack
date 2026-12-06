import type { ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { canViewPath, useMyAccess } from '@/hooks/auth/use-my-access'

/**
 * Renders the page straight away. Only when the instance enforces role
 * permissions and the person's role cannot view this page does it show a
 * short notice instead. The permissions are loaded once per session, not per
 * page, and the server still checks every request behind the page.
 */
export function PageAccess({ pathname, children }: { pathname: string; children: ReactNode }) {
  const { data } = useMyAccess()
  if (canViewPath(data, pathname)) return children
  return (
    <p role="alert">
      Your role cannot view this page. <Link to="/">Return home</Link>
    </p>
  )
}
