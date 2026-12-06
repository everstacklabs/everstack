import { useEffect, useState, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { pageResource } from '@/lib/page-resource'

export function PageAccess({ pathname, children }: { pathname: string; children: ReactNode }) {
  const resource = pageResource(pathname)
  if (resource === null) return children
  return <CheckedPage key={pathname} resource={resource}>{children}</CheckedPage>
}

function CheckedPage({ resource, children }: { resource: string; children: ReactNode }) {
  const [status, setStatus] = useState(0)
  const [attempt, setAttempt] = useState(0)
  useEffect(() => {
    const controller = new AbortController()
    fetch('/api/access/pages/' + encodeURIComponent(resource), {
      credentials: 'same-origin', cache: 'no-store', signal: controller.signal,
    }).then(response => {
      if (!controller.signal.aborted) setStatus(response.status)
    }).catch(() => {
      if (!controller.signal.aborted) setStatus(503)
    })
    return () => controller.abort()
  }, [resource, attempt])

  if (status === 204) return children
  if (status === 0) return <p role="status">Checking page access…</p>
  if (status === 403) return <p role="alert">Your role cannot view this page. <Link to="/">Return home</Link></p>
  return <p role="alert">Could not verify page access. <button onClick={() => {
    setStatus(0)
    setAttempt(value => value + 1)
  }}>Try again</button></p>
}
