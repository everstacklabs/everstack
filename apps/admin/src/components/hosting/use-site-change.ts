import { useQueryClient } from '@tanstack/react-query'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { ProjectError } from '@/server/hosting-projects'
import { productionQuery, useProjectChange } from './use-projects'

type Action = (signal: AbortSignal) => Promise<void | (() => void)>
export type SiteStep = 'edit' | 'check' | 'retry' | 'reload' | 'stop'

// Map a failed write to the only next step the person may take. Nothing
// here repeats a request: an ambiguous outcome must be checked first.
export function nextStep(error: unknown): SiteStep {
  if (!(error instanceof ProjectError)) return 'check'
  if (error.reason === 'missing' || error.reason === 'denied') return 'stop'
  if (error.reason === 'changed' || error.reason === 'conflict') return 'reload'
  return error.reason === 'unknown' ? 'check' : 'edit'
}

export function useSiteChange() {
  const client = useQueryClient()
  const key = useHostingKey()
  const change = useProjectChange()
  function refresh(slugs: (string | undefined)[]) {
    change.refresh()
    for (const slug of slugs) if (slug) void client.invalidateQueries({ queryKey: productionQuery(key, slug).queryKey })
    void client.invalidateQueries({ queryKey: ['hosting-directory', ...key] })
  }
  // Reads pass no slugs. A write refreshes the source, the destination, the
  // directory and the unplaced inventory once it settles.
  function run(action: Action, slugs?: (string | undefined)[]) {
    return change.run(async (signal) => {
      let after
      try {
        after = await action(signal)
      } finally {
        if (signal.aborted) {
          // An interrupted write may have committed. Mark the old scope stale
          // without starting reads under another caller's credentials.
          for (const prefix of ['hosting-projects', 'hosting-production', 'hosting-directory', 'hosting-unplaced']) {
            void client.invalidateQueries({ queryKey: [prefix, ...key], refetchType: 'none' })
          }
        } else if (slugs) refresh(slugs)
      }
      if (!signal.aborted) after?.()
    })
  }
  return { ...change, refresh, run }
}
