import type { Picker } from './hosting-navigation'
import type { HostingChoice, HostingInfo, HostingSection } from './hosting-scope'

type Target = Picker | 'app' | 'release'

export function hostingTarget(kind: Target, { id, releaseId }: HostingChoice, project?: HostingInfo['project']) {
  const params = { sandboxId: id }
  if (kind === 'jobs') return { to: '/deployments/sandboxes/$sandboxId/automations', params } as const
  if (kind === 'machines') return project
    ? { to: '/hosting/$project/production', params: { project: project.slug }, search: { sandbox: id } } as const
    : { to: '/deployments/sandboxes/$sandboxId', params } as const
  if (kind === 'stores') return { to: '/hosting/databases/$databaseId', params: { databaseId: id } } as const
  if (kind === 'release' && releaseId) {
    return { to: '/hosting/apps/$sandboxId/releases/$releaseId', params: { sandboxId: id, releaseId } } as const
  }
  return {
    to: '/hosting/apps/$sandboxId', params,
    hash: kind === 'deployments' ? 'releases' : undefined,
    search: kind === 'variables' || kind === 'domains' ? { tab: kind } : {},
  } as const
}

export function hostingSection(tab?: string, hash?: string, release?: string): HostingSection {
  if (release || tab === 'releases' || (!tab && hash === 'releases')) return 'deployments'
  if (tab === 'variables' || tab === 'domains') return tab
  return 'overview'
}

export function hostingCommands(info: HostingInfo) {
  const choices = (kind: Target, label: string, rows: HostingChoice[]) =>
    rows.map((choice) => ({
      label, name: choice.name, target: {
        ...hostingTarget(kind, choice, info.project),
        ...(info.project && kind !== 'machines' && { state: { hostingProject: info.project } }),
      },
      keywords: [choice.name, label, choice.domain ?? '', choice.releaseId ?? ''],
    }))
  return [
    ...(info.projects ?? []).map(({ name, slug }) => ({
      label: 'Project', name, keywords: [name, slug, 'Project'],
      target: { to: '/hosting/$project/production', params: { project: slug } } as const,
    })),
    ...choices('app', 'App', info.deployments),
    ...choices('stores', 'Database', info.stores),
    ...choices('machines', 'Sandbox', info.machines ?? []),
    ...choices('release', 'Release', info.releases ?? []),
    ...choices('deployments', 'Deployments', info.deployments),
    ...choices('variables', 'Variables', info.variables),
    ...choices('domains', 'Domains', info.domains),
  ]
}
