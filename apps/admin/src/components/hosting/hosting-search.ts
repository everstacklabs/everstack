import { z } from 'zod'

const databaseId = z.string().uuid().toLowerCase().optional().catch(undefined)
export const appSearch = z.object({
  tab: z.enum(['logs', 'load', 'variables', 'domains', 'settings']).optional().catch(undefined),
  database: databaseId,
  disconnect: databaseId,
}).transform(({ tab, database, disconnect }) => ({
  tab,
  // Only one explicit intent can preselect a database. Neither commits it.
  database: tab === 'variables' && !disconnect ? database : undefined,
  disconnect: tab === 'variables' && !database ? disconnect : undefined,
}))

export type AppSearch = Partial<z.output<typeof appSearch>>
export const databaseSearch = z.object({ tab: z.literal('settings').optional().catch(undefined) })

// Do not pass encoded path separators or relative segments on to a gateway.
export function resourceId(id: string) {
  return id !== '.' && id !== '..' && /^[a-z0-9_][a-z0-9_.:-]{0,255}$/i.test(id)
}
