import { z } from 'zod'

const databaseId = z.string().uuid().toLowerCase().optional().catch(undefined)
export const appSearch = z.object({
  tab: z.enum(['releases', 'logs', 'load', 'variables', 'domains', 'shell', 'settings']).optional().catch(undefined),
  database: databaseId,
  disconnect: databaseId,
}).transform(({ tab, database, disconnect }) => ({
  tab,
  // Only one explicit intent can preselect a database. Neither commits it.
  database: tab === 'variables' && !disconnect ? database : undefined,
  disconnect: tab === 'variables' && !database ? disconnect : undefined,
}))

export type AppSearch = Partial<z.output<typeof appSearch>>
export const databaseSearch = z.object({ tab: z.enum(['connect', 'settings']).optional().catch(undefined) })
export type DatabaseTab = z.output<typeof databaseSearch>['tab']
export type ProductionSearch = { sandbox?: string; service?: string; tab?: 'settings' | 'files' | 'overview' }
export const productionSearch = z.object({
  sandbox: z.string().refine(resourceId).optional().catch(undefined),
  service: z.string().refine(resourceId).optional().catch(undefined),
  tab: z.enum(['files', 'overview', 'settings']).optional().catch(undefined),
}).transform(({ sandbox, service, tab }): ProductionSearch => {
  if (sandbox && service) return {}
  if (service) return { service, tab }
  return sandbox ? { sandbox, tab: tab === 'settings' ? tab : undefined } : {}
})

export function bucketTarget(project: string, service: string, tab?: 'settings') {
  return { to: '/hosting/$project/production', params: { project }, search: { service, tab } } as const
}

export function siteTarget(project: string, service: string, tab: 'overview' | 'settings' = 'overview') {
  return { to: '/hosting/$project/production', params: { project }, search: { service, tab } } as const
}

export function nativeSite(slug: string, tab: 'overview' | 'versions' | 'settings' = 'overview') {
  return { to: '/sites/$slug', params: { slug }, search: { tab } } as const
}

// Do not pass encoded path separators or relative segments on to a gateway.
export function resourceId(id: string) {
  return id !== '.' && id !== '..' && /^[a-z0-9_][a-z0-9_.:-]{0,255}$/i.test(id)
}
