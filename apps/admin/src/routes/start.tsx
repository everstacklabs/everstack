import { useEffect } from 'react'
import { createFileRoute, Navigate } from '@tanstack/react-router'
import { reportPlaygroundOpened } from '@/lib/onboarding-events'

// Where Cloud onboarding hands a new organization over: the gateway path's
// first-request step, with nothing to choose first. It is a path because the
// instance relay keeps only the path of its redirect target, never the query,
// so `/?obPath=gateway&obStep=test` cannot be linked to directly.
export const Route = createFileRoute('/start')({
  component: StartPage,
})

function StartPage() {
  useEffect(() => {
    reportPlaygroundOpened()
  }, [])
  return (
    <Navigate to="/" search={{ obPath: 'gateway', obStep: 'test' }} replace />
  )
}
