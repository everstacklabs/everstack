import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { releaseKind } from '@/components/deployments/sandbox/deployments/release-model'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { ProjectError } from '@/server/hosting-projects'
import { readPushSettings } from '@/server/hosting-push'
import type { AppDetail } from './app-detail'
import type { ProjectService } from './project-navigation'
import { useRefreshProduction } from './use-projects'

export function usePushSettings(detail: AppDetail, service?: ProjectService, saving = false) {
  const { current, node, app } = detail
  const key = useHostingKey()
  const refresh = useRefreshProduction(service?.environment.project.slug)
  const [stale, setStale] = useState(false)
  const target = {
    gateway: key[0], organization: key[1], sandbox: node.id, instance: detail.machine.tenantId || key[1] || undefined,
    project: service?.environment.project.id, environment: service?.environment.id, active: app.active_release ?? '',
  }
  // The serving release can be older than the first page of history.
  const web = !node.worker && (!service || service.item.kind === 'app') && (!current || releaseKind(current) === 'github')
  const live = web && app.published && !!target.active && (!current || current.state === 'live')
  const enabled = live && detail.capabilities.pushDeploys === true
  const queryKey = ['hosting-push-deploy', target, key[2], service?.item.id]
  const query = useQuery({
    queryKey, enabled, gcTime: 0, retry: false, refetchOnMount: 'always',
    queryFn: async ({ signal }) => {
      try {
        return await readPushSettings(target, signal)
      } catch (error) {
        if (signal.aborted || !(error instanceof ProjectError) || error.reason !== 'changed') throw error
        setStale(true)
        detail.history.refetch()
        refresh()
        return readPushSettings(target, signal)
      }
    },
    refetchOnWindowFocus: !saving,
    refetchInterval: ({ state }) => state.data && !saving ? 15_000 : false,
  })
  const settings = enabled && query.isSuccess ? query.data : null
  return { target, web, live, enabled, settings, queryKey, query, refresh, stale, setStale }
}
