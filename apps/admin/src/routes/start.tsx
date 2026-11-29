import { useEffect, useRef } from 'react'
import { createFileRoute, Navigate } from '@tanstack/react-router'
import { useSession } from '@/hooks/auth/use-auth'
import { reportPlaygroundOpened } from '@/lib/onboarding-events'

// Where Cloud onboarding hands a new organization over: the gateway path's
// first-request step, with nothing to choose first. It is a path because the
// instance relay keeps only the path of its redirect target, never the query,
// so `/?obPath=gateway&obStep=test` cannot be linked to directly.
export const Route = createFileRoute('/start')({
  component: StartPage,
})

function StartPage() {
  // useSession identifies the user and their organization to analytics in an
  // effect of its own. Calling it here, before the effect below, runs that
  // identification first (a component's effects run in the order they are
  // declared), so the event carries the organization group the funnel joins
  // on. Reported from a bare mount effect it would fire before the auth
  // guard's copy of that effect, with no organization on it.
  const { data: session } = useSession()
  const authenticated = session?.authenticated === true
  const reported = useRef(false)
  useEffect(() => {
    if (!authenticated || reported.current) return
    reported.current = true
    reportPlaygroundOpened()
  }, [authenticated])
  return (
    <Navigate to="/" search={{ obPath: 'gateway', obStep: 'test' }} replace />
  )
}
