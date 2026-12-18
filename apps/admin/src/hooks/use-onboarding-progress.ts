import { useEffect, useMemo } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { create } from 'zustand'
import { getOnboardingProgress } from '@/server/onboarding'
import { buildProgress, EMPTY_PROGRESS, type MapProgress } from '@/lib/onboarding-map/progress'

export const ONBOARDING_PROGRESS_KEY = ['onboarding', 'progress'] as const

// How often progress is read. Fast while something the user just did is
// expected to land, slow otherwise. Never while the tab is hidden.
export const LISTENING_INTERVAL_MS = 3_000
export const IDLE_INTERVAL_MS = 15_000
// A step stops listening on its own after this long without a new action,
// so an abandoned step does not keep the fast poll running.
export const LISTENING_TTL_MS = 3 * 60_000

interface ListeningStore {
  // What is being listened for (a step id, or the kit), and until when.
  until: Record<string, number>
  listen: (key: string, now?: number) => void
  stop: (key: string) => void
  prune: (now?: number) => void
}

export const useListeningStore = create<ListeningStore>()((set) => ({
  until: {},
  listen: (key, now = Date.now()) =>
    set((s) => ({ until: { ...s.until, [key]: now + LISTENING_TTL_MS } })),
  stop: (key) =>
    set((s) => {
      if (!(key in s.until)) return s
      const { [key]: _gone, ...rest } = s.until
      return { until: rest }
    }),
  prune: (now = Date.now()) =>
    set((s) => {
      const live = Object.entries(s.until).filter(([, t]) => t > now)
      return live.length === Object.keys(s.until).length
        ? s
        : { until: Object.fromEntries(live) }
    }),
}))

export function pollInterval(listening: boolean): number {
  return listening ? LISTENING_INTERVAL_MS : IDLE_INTERVAL_MS
}

export function useOnboardingProgress(enabled = true) {
  const queryClient = useQueryClient()
  const listening = useListeningStore((s) => Object.keys(s.until).length > 0)
  const prune = useListeningStore((s) => s.prune)
  const stop = useListeningStore((s) => s.stop)

  const query = useQuery({
    queryKey: ONBOARDING_PROGRESS_KEY,
    queryFn: getOnboardingProgress,
    enabled,
    refetchInterval: pollInterval(listening),
    // Paused while the tab is hidden; one read when it comes back.
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: true,
    staleTime: 0,
    retry: 1,
  })

  const progress: MapProgress = useMemo(
    () => (query.data ? buildProgress(query.data) : EMPTY_PROGRESS),
    [query.data],
  )

  // A milestone that landed is no longer listened for; expired entries go
  // on the same tick as each read.
  useEffect(() => {
    for (const id of progress.done) stop(id)
    prune()
  }, [progress, query.dataUpdatedAt, stop, prune])

  // Starting to listen should not wait out the rest of a slow interval.
  useEffect(() => {
    if (listening) void queryClient.invalidateQueries({ queryKey: ONBOARDING_PROGRESS_KEY })
  }, [listening, queryClient])

  return {
    progress,
    loaded: query.data !== undefined,
    failed: query.isError && query.data === undefined,
    listening,
    refetch: query.refetch,
  }
}
