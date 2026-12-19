import { useEffect, useState, type ReactNode } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Retry } from '@/components/hosting/detail-parts'
import { HostingSkeleton } from '@/components/hosting/hosting-skeleton'

/** How long an unanswered capability read shows only the loading state. */
export const SETTLE_WAIT_MS = 2000

/**
 * A Deployments page while the gateway has not said whether it is on, for a
 * person known to have it. A failed or slow read is no answer, so the page
 * neither opens, goes elsewhere nor says it does not exist: it waits while
 * the layout keeps asking, and after a moment offers to ask now.
 */
export function Undecided({ children }: { children?: ReactNode }) {
  const client = useQueryClient()
  const [waited, setWaited] = useState(false)
  useEffect(() => {
    const timer = setTimeout(() => setWaited(true), SETTLE_WAIT_MS)
    return () => clearTimeout(timer)
  }, [])
  if (!waited) return <div className="hosting-page"><HostingSkeleton /></div>
  return (
    <div className="hosting-page">
      <Retry onRetry={() => void client.refetchQueries({ queryKey: ['hosting-capabilities'] })}>
        Still waiting for this instance to answer.{children && <> {children}</>}
      </Retry>
    </div>
  )
}
