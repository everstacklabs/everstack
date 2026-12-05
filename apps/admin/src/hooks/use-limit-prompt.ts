import { useEffect, useRef } from 'react'
import { useLicenseStatus } from '@/hooks/license/use-license-status'
import { reportLimitPrompt } from '@/lib/onboarding-events'

/** Report one impression per mounted prompt, including prompts revealed later. */
export function useLimitPrompt(limit: string, visible = true) {
  const { data } = useLicenseStatus()
  const plan = data?.license?.tier?.toLowerCase() ?? 'unknown'
  const shown = useRef(false)
  useEffect(() => {
    if (!visible || shown.current) return
    shown.current = true
    reportLimitPrompt('shown', limit, plan)
  }, [visible, limit, plan])
  return () => reportLimitPrompt('clicked', limit, plan)
}
