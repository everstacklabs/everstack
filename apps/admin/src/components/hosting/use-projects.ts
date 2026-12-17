import { useLayoutEffect, useRef, useState } from 'react'
import { queryOptions, useQuery, useQueryClient } from '@tanstack/react-query'
import { commitTitle } from '@/components/deployments/sandbox/deployments/release-model'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { hostingCapabilitiesQuery, useTrackHostingWrite } from '@/hooks/use-hosting-capabilities'
import { getActiveOrgId, subscribeActiveOrg } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { useHostingRedesign } from '@/lib/hosting-redesign'
import type { ProductAccess } from '@/server/hosting-policy'
import {
  listProjects, ProjectError, readProduction, unplacedProducts, unplacedResources, type Inventory, type ProductInventory,
} from '@/server/hosting-projects'
import { listSandboxInstances } from '@/server/sandbox'
import { sandboxRelease } from '@/server/sandbox-app'
import type { AppNode } from './map-model'
import { machineMark } from './project-model'
import { excerpt, releaseSource } from './release-summary'

const options = { retry: false, gcTime: 0, staleTime: 15_000 } as const
type Key = ReturnType<typeof useHostingKey>

export function useProjectCapabilities(enabled = true) {
  const key = useHostingKey()
  const redesign = useHostingRedesign()
  const query = useQuery({ ...hostingCapabilitiesQuery(key), enabled })
  const caps = query.data
  // An errored refresh can retain the last successful decision in the
  // cache. Drop expanded observers until access is confirmed.
  const expanded = caps?.feature?.('buckets') || caps?.feature?.('product_placements')
  if (caps && expanded && (!query.isSuccess || !redesign || !key[2])) {
    return { ...query, data: { ...caps, feature: (name: Parameters<typeof caps.feature>[0]) =>
      !['buckets', 'product_placements', 'sites', 'can_place_sites'].includes(name) && caps.feature(name) } }
  }
  return query
}

export function useProjects(enabled = true) {
  const key = useHostingKey()
  return useQuery({
    ...options, enabled, queryKey: ['hosting-projects', ...key],
    queryFn: ({ signal }) => listProjects(signal),
  })
}

export function useUnplaced(enabled = true, duplicateMode?: string, access?: ProductAccess) {
  const key = useHostingKey()
  const products = access?.sites
  const duplicates = duplicateMode ?? (products && access.duplicates ? 'duplicates' : undefined)
  return useQuery({
    ...options, enabled, queryKey: ['hosting-unplaced', ...key, ...(duplicates ? [duplicates] : []),
      ...(products ? [access.mode] : [])],
    queryFn: ({ signal }): Promise<Inventory & Partial<ProductInventory>> =>
      products ? unplacedProducts(signal, !!duplicates) : unplacedResources(signal, !!duplicates),
  })
}

// Decorate workers and machines from one bounded inventory page. Membership
// always comes from the environment, even when a mark is missing or stale.
export function useMachineMarks(load = false) {
  const key = useHostingKey()
  return useQuery({
    ...options, enabled: load, queryKey: ['hosting-marks', ...key], gcTime: 30_000,
    queryFn: async ({ signal }) => {
      const limit = 100
      const page = await listSandboxInstances(key[1] ?? '', { limit }, signal)
      return new Map(page.instances.slice(0, limit).map((machine) => [machine.id, machineMark(machine)]))
    },
  }).data
}

export function productionQuery(key: Key, slug: string, access?: ProductAccess) {
  const mode = access?.mode
  return queryOptions({
    ...options, enabled: !!slug, queryKey: ['hosting-production', ...key, slug, ...(mode ? [mode] : [])],
    queryFn: ({ signal }) => readProduction(slug, signal, access),
  })
}

// Reuse the card's release on Overview without loading the app or its deployment history.
export function useProjectRelease(app?: AppNode) {
  const key = useHostingKey()
  const id = app?.releaseId
  return useQuery({
    ...options, enabled: !!id, queryKey: ['hosting-caption', ...key, app?.id, id], gcTime: 30_000,
    queryFn: async ({ signal }) => {
      if (!app || !id) return null
      const request = AbortSignal.any([signal, AbortSignal.timeout(15_000)])
      const release = await sandboxRelease(app.id, id, request)
      request.throwIfAborted()
      if (release?.id !== id) return null
      return {
        title: excerpt(commitTitle(release)), when: release.created_at,
        source: (release.state === 'live' || release.state === 'unhealthy') && release.ref?.trim()
          ? releaseSource(release) : undefined,
      }
    },
  }).data
}

// Service writes also change the environment snapshot used by the map. The
// project and sandbox share a route, so returning does not always remount it.
export function useRefreshProduction(slug?: string) {
  const client = useQueryClient()
  const key = useHostingKey()
  return () => {
    if (!slug) return
    void client.invalidateQueries({ queryKey: productionQuery(key, slug).queryKey })
    void client.invalidateQueries({ queryKey: ['hosting-marks', ...key] })
  }
}

// Keep confirmations (including job commands) in the open form only. A
// scope change unmounts the form and cancels the whole sequential operation.
export function useProjectChange() {
  const client = useQueryClient()
  const key = useHostingKey()
  const active = useRef<AbortController | null>(null)
  const [error, setError] = useState<ProjectError>()
  const [busy, setBusy] = useState(false)
  useTrackHostingWrite(busy)
  useLayoutEffect(() => () => active.current?.abort(), [])

  function refresh(slug?: string) {
    for (const prefix of ['hosting-projects', 'hosting-unplaced', 'hosting-policy', 'hosting-marks', 'hosting-start-databases']) {
      void client.invalidateQueries({ queryKey: [prefix, ...key] })
    }
    if (slug) void client.invalidateQueries({ queryKey: productionQuery(key, slug).queryKey })
  }

  async function run(action: (signal: AbortSignal) => Promise<void>) {
    if (active.current) return
    if (key[0] !== getApiBaseUrl() || key[1] !== getActiveOrgId()) return
    const request = new AbortController()
    // The transport switches organizations synchronously. Abort before a
    // pending write can enqueue the next request with the new header.
    const unsubscribe = subscribeActiveOrg(() => request.abort())
    active.current = request
    setBusy(true)
    setError(undefined)
    try {
      await action(request.signal)
    } catch (failure) {
      if (request.signal.aborted) return
      const problem = failure instanceof ProjectError ? failure
        : new ProjectError('Couldn’t confirm the change. Check the project before trying again.', 'unknown')
      setError(problem)
      if (problem.reason === 'denied') {
        refresh()
        void client.invalidateQueries({ queryKey: ['hosting-capabilities', ...key] })
      }
    } finally {
      unsubscribe()
      active.current = null
      if (!request.signal.aborted) setBusy(false)
    }
  }
  return { run, busy, error, clear: () => setError(undefined), refresh }
}
