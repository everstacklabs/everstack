import { queryOptions, useQueries } from '@tanstack/react-query'
import { useState } from 'react'
import { isSandboxRunning } from '@/components/deployments/sandbox/lifecycle'
import { networkRule, sandboxNetworkMode } from '@/components/deployments/sandbox/sandbox-model'
import { useDatabases } from '@/components/deployments/sandbox/deployments/use-databases'
import { deployCapabilitiesOptions, useDeployCapabilities } from '@/components/deployments/sandbox/deployments/use-deployments'
import { useSandboxInstances } from '@/hooks/deployments/use-sandbox'
import { useSites } from '@/hooks/sites/use-sites'
import { getActiveOrgId } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { sandboxApp } from '@/server/sandbox-app'
import { appSnapshot, buildMap } from './map-model'
import { PAGE_SIZE } from './inventory'
import { useHostingAccess } from './use-hosting-access'
import { useHostingInventory } from './use-hosting-inventory'

export { PAGE_SIZE }

// Reading a published app also probes its guest. Share a queue between
// cards, including retries, and discard queued reads when leaving a page.
function createAppReader() {
  const waiting: Array<() => void> = []
  let active = 0
  return async (id: string, signal: AbortSignal) => {
    if (active < 3) active++
    else await new Promise<void>((start) => waiting.push(start))
    try {
      signal.throwIfAborted()
      const timeout = AbortSignal.any([signal, AbortSignal.timeout(15_000)])
      return appSnapshot(await sandboxApp(id, undefined, timeout, { limit: 1 }))
    } finally {
      const next = waiting.shift()
      if (next) next()
      else active--
    }
  }
}

export function useHostingMap(page: number, detail?: { appId?: string }) {
  const scope = useHostingAccess(!!detail)
  const { access, query, sites, databases, showSites, showDatabases, policy } = scope
  const { queries: extraQueries, problems: otherProblems, agents, buckets, ...extra } = useHostingInventory(
    detail ? { ...access, agents: false, storage: false } : access,
  )
  const inventory = useSandboxInstances(
    { limit: PAGE_SIZE, offset: page * PAGE_SIZE },
    { enabled: access.sandboxes, live: false },
  )
  const siteList = useSites(showSites && !detail)
  const catalog = useDatabases(showDatabases, { live: !!detail })
  // Older gateways may return their entire in-memory list despite the limit.
  const rows = access.sandboxes ? inventory.data?.instances ?? [] : []
  const start = rows.length > PAGE_SIZE ? page * PAGE_SIZE : 0
  // An open app already has the full deployment read, including its health
  // probe. Do not issue a second probe for the navigation picker.
  const boxes = rows.slice(start, start + PAGE_SIZE).filter((box) => box.id !== detail?.appId)
  // Only the enabled bit is gateway-wide. The deployment form checks the
  // chosen sandbox's own managed release, plan and variable capabilities.
  const first = useDeployCapabilities(boxes[0]?.id ?? '')
  // The first sandbox can disappear between listing and checking it.
  const alternateId = first.isError || first.data?.missing ? boxes[1]?.id : undefined
  const alternate = useDeployCapabilities(alternateId ?? '')
  const capabilities = alternateId ? alternate : first
  const appsEnabled = !!boxes.length && capabilities.isSuccess && capabilities.data.enabled
  const [read] = useState(createAppReader)
  const instance = getApiBaseUrl()
  const apps = useQueries({
    queries: appsEnabled ? boxes.map(({ id }) => queryOptions({
      queryKey: ['hosting-app', instance, getActiveOrgId(), id],
      queryFn: ({ signal }: { signal: AbortSignal }) => read(id, signal),
      retry: false,
      gcTime: 0,
      // Bound health probes even if a gateway stops processing its queue.
      // A pending capture can take three attempts, spaced 90 seconds apart.
      refetchInterval: ({ state }) => {
        if (state.status !== 'success' || !state.data?.preview || state.data.preview.ready) return false
        return state.dataUpdateCount <= 3 ? 5_000 : state.dataUpdateCount <= 10 ? 30_000 : false
      },
      refetchOnWindowFocus: ({ state }) => !!state.data?.preview,
      refetchOnReconnect: false,
    })) : [],
  })

  const reads = boxes.map((sandbox, i) => ({
    sandbox, app: apps[i]?.data ?? null, failed: apps[i]?.isError,
    pending: capabilities.isPending || apps[i]?.isPending,
  }))
  const visibleCatalog = showDatabases && catalog.isSuccess ? catalog.data : undefined
  const visibleSites = showSites ? siteList.data : undefined
  const map = buildMap(reads, visibleCatalog?.services ?? [], visibleSites ?? [], agents, buckets)
  // A mixed Docker and microVM inventory can have different variable and
  // link capabilities. Only check eligible apps on this page, never probe
  // another guest or assume that the first machine speaks for them all.
  const managed = map.apps.filter((app) => scope.editApp(app.id) && (app.release?.linkable || app.databases.length))
  const tools = useQueries({ queries: managed.map((app) => deployCapabilitiesOptions(app.id)) })
  const appTools = new Map(managed.map((app, i) => [app.id, tools[i].isSuccess ? tools[i].data : undefined]))
  const queries = [
    ...(access.sandboxes ? [inventory, databases] : []),
    ...(access.deploy ? [policy] : []),
    ...(boxes.length ? [capabilities] : []),
    ...(access.sites ? [sites] : []),
    ...(showSites && !detail ? [siteList] : []),
    ...(showDatabases ? [catalog] : []),
    ...extraQueries, ...apps, ...tools,
  ]
  const problems = [
    ...otherProblems,
    access.deploy && policy.isError && 'production access',
    access.sandboxes && inventory.isError && 'sandboxes',
    boxes.length && capabilities.isError && 'app hosting',
    tools.some((tool) => tool.isError) && 'deployment settings',
    access.sandboxes && (databases.isError || (showDatabases && catalog.isError)) && 'databases',
    access.sites && (sites.isError || (showSites && siteList.isError)) && 'sites',
  ].filter(Boolean)
  return {
    ...extra, map, appTools, access, appsEnabled, showDatabases, showSites, scope,
    databaseError: databases.isError || (showDatabases && catalog.isError),
    inventoryError: inventory.isError,
    targets: appsEnabled && access.deploy
      ? boxes.filter((box, i) => scope.editApp(box.id) && isSandboxRunning(box) && networkRule(sandboxNetworkMode(box)) !== 'deny' &&
        apps[i]?.isSuccess && !apps[i].data?.building)
      : [],
    catalog: visibleCatalog,
    sites: showSites ? sites.data : undefined,
    total: access.sandboxes ? inventory.data?.total : undefined,
    running: boxes.filter(isSandboxRunning).length,
    appsOff: !!boxes.length && capabilities.data?.enabled === false,
    sitesOff: access.sites && sites.data?.hostingEnabled === false,
    accessError: query.isError || query.data?.unavailable,
    problems,
    loading: query.isPending || (access.sandboxes && inventory.isPending),
    appsPending: reads.some((read) => read.pending),
    toolsPending: tools.some((tool) => tool.isPending),
    toolsError: tools.some((tool) => tool.isError),
    databasesPending: access.sandboxes && (databases.isPending || (showDatabases && catalog.isPending)),
    sitesPending: access.sites && (sites.isPending || (showSites && siteList.isPending)),
    refreshing: query.isFetching || queries.some((q) => q.isFetching),
    retryAccess: query.refetch,
    retryFailed: () => queries.filter((q) => q.isError && !q.isFetching).forEach((q) => void q.refetch()),
  }
}
