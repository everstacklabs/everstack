import type { AppNode } from './map-model'
import { PAGE_SIZE } from './inventory'
import type { useHostingMap } from './use-hosting-map'

type Overview = ReturnType<typeof useHostingMap>

export function mainApp(apps: AppNode[]) {
  return apps.find((app) => !app.worker && app.status === 'Live' && app.host)
}

export function partialApps({ map, total }: Pick<Overview, 'map' | 'total'>) {
  return (total !== undefined && total > PAGE_SIZE) || map.sandboxes.some((read) => read.failed)
}

export function issueCount(issues: Overview['issues']) {
  if (issues) return String(issues.count) + (issues.truncated ? '+' : '')
}

export function domainsFor(apps: AppNode[]) {
  const web = apps.filter((app) => !app.worker)
  const custom = web.filter((app) => app.domain)
  const verified = custom.find((app) => app.verified && app.status === 'Live') ?? custom.find((app) => app.verified)
  const pending = custom.filter((app) => !app.verified)
  const primary = verified ?? mainApp(web) ?? web.find((app) => app.host) ?? pending[0]
  const host = verified?.domain || primary?.host || primary?.domain
  const all = new Set(web.flatMap(({ domain, host }) => [domain, host].filter(Boolean)))
  const waiting = new Set(pending.map((app) => app.domain)).size
  const more = pending.some((app) => app.domain === host) ? '' : ' more'
  return {
    host, target: pending[0] ?? primary, waiting,
    detail: waiting ? `${waiting}${more} waiting for DNS` : all.size ? `${all.size} in total` : undefined,
  }
}
