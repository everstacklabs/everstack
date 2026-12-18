import { useQueryClient } from '@tanstack/react-query'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { ProjectError } from '@/server/hosting-projects'
import { useProjectChange } from './use-projects'

type Action = (signal: AbortSignal) => Promise<void | (() => void)>

export function useBucketChange(onDenied?: () => void) {
  const client = useQueryClient()
  const key = useHostingKey()
  const change = useProjectChange()
  function refresh(slug?: string) {
    change.refresh(slug)
    void client.invalidateQueries({ queryKey: ['hosting-directory', ...key] })
    void client.invalidateQueries({ queryKey: ['hosting-bucket', ...key] })
    void client.invalidateQueries({ queryKey: ['storage-usage'] })
  }
  function run(action: Action, write?: { slug?: string }) {
    return change.run(async (signal) => {
      let denied = false
      let afterRefresh
      try {
        afterRefresh = await action(signal)
      } catch (error) {
        denied = error instanceof ProjectError && error.reason === 'denied'
        if (!signal.aborted && denied) onDenied?.()
        throw error
      } finally {
        if (signal.aborted || denied) {
          // An interrupted request may have committed. Mark the old scope
          // stale without starting reads with another caller's credentials.
          for (const prefix of ['hosting-projects', 'hosting-production', 'hosting-directory', 'hosting-bucket']) {
            void client.invalidateQueries({ queryKey: [prefix, ...key], refetchType: 'none' })
          }
          if (write) void client.invalidateQueries({ queryKey: ['storage-usage'], refetchType: 'none' })
        } else if (write) refresh(write.slug)
      }
      // Closing a palette or navigating away unmounts the form and aborts
      // its controller. Start the refresh before either can happen.
      if (!signal.aborted) afterRefresh?.()
    })
  }
  return { ...change, refresh, run, write: (slug: string | undefined, action: Action) => run(action, { slug }) }
}
