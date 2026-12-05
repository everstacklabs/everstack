import { useCallback, useMemo } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useMetricsClock } from '@/hooks/observability/use-metrics'
import { ISSUES_KEY } from '@/hooks/observability/use-issues'
import {
  liveStepMs,
  presetMs,
  resolveWindow,
  type RangeKey,
  type TimeWindow,
} from '@/components/observability/metrics/time-window'

/**
 * The Issues window, resolved like the Metrics page: presets end at the
 * current minute and advance on their own, custom from/to stay fixed, and the
 * window is half-open [start, end) as the server reads it.
 */
export function useIssuesWindow(range: RangeKey, from?: string, to?: string) {
  const queryClient = useQueryClient()
  const isCustom = range === 'custom' && !!from && !!to
  const { now, refresh: advance } = useMetricsClock(!isCustom, liveStepMs(presetMs(range)))
  const window_: TimeWindow = useMemo(() => resolveWindow(range, from, to, now), [range, from, to, now])
  const bounds = useMemo(
    () => ({ from: new Date(window_.start), to: new Date(window_.end) }),
    [window_],
  )

  // The clock's refresh only invalidates metrics queries; a custom window
  // does not move, so the Issues queries are refetched here.
  const refresh = useCallback(() => {
    advance()
    void queryClient.invalidateQueries({ queryKey: ISSUES_KEY })
  }, [advance, queryClient])

  return { window: window_, ...bounds, now, refresh }
}
