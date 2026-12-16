import { sandboxTitle } from '@/components/deployments/sandbox/sandbox-model'
import type { HostingInfo } from '@/components/layout/shell/hosting-scope'
import { releaseNumber } from './app-detail'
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

export function hostingInfo(data: Overview, current?: AppNode): HostingInfo {
  const { access, map, targets, issues } = data
  const apps = current ? [current, ...map.apps.filter((app) => app.id !== current.id)] : map.apps
  const target = ({ id, name }: AppNode) => ({ id, name })
  return {
    name: data.instanceName,
    databases: data.showDatabases,
    stores: map.databases.map(({ id, name }) => ({ id, name })),
    sites: data.showSites && (map.sites.length > 0 || !access.sandboxes || !!current),
    issues: issues?.count ? issueCount(issues) : undefined,
    waiting: data.appsPending || partialApps(data) ? undefined : domainsFor(apps).waiting,
    deployments: apps.map(target),
    releases: apps.flatMap(({ id, name, releaseId }) => releaseId ? [
      { id, name: name + ' release ' + releaseNumber(releaseId), releaseId },
    ] : []),
    variables: apps.filter((app) => {
      const caps = data.appTools.get(app.id)
      return caps?.variables && (!app.worker || caps.workers)
    }).map(target),
    jobs: access.deploy ? targets.map((box) => ({ id: box.id, name: sandboxTitle(box) })) : [],
    domains: apps.filter((app) => !app.worker && (app.host || app.domain)).map((app) =>
      ({ ...target(app), domain: app.domain || app.host })),
  }
}
