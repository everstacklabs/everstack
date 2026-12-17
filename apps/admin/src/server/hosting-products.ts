import { z } from 'zod'
import { publicAddress } from '@/lib/hosting-address'

export const placementId = z.string().regex(/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/)
  .refine((value) => value !== '00000000-0000-0000-0000-000000000000')
export const componentSlug = z.string().regex(/^[a-z][a-z0-9-]{0,46}[a-z0-9]$/)
export const componentName = z.string().min(1).refine((name) =>
  name === name.trim() && !/\p{Cc}/u.test(name) && new TextEncoder().encode(name).length <= 96)

// A native slug can start with a digit and is independent of the project label.
const nativeSlug = z.string().regex(/^[a-z0-9][a-z0-9-]{0,61}[a-z0-9]$/)
const status = z.enum(['active', 'disabled'])
const count = z.number().int().nonnegative().safe()
const summary = z.object({
  slug: nativeSlug, status, current_version: z.number().int().positive().safe().optional(),
  file_count: count, total_bytes: count, last_published_at: z.string().datetime({ offset: true }).optional(),
  url: z.string().optional(),
})
const site = summary.transform((data): z.infer<typeof summary> => ({
  ...data,
  url: data.status === 'active' && data.current_version ? publicAddress(data.url)?.href : undefined,
}))

export const unplacedSite = z.object({
  kind: z.literal('site'), id: placementId, name: nativeSlug, status, product: site,
}).refine((row) => row.name === row.product.slug && row.status === row.product.status)

const grouping = z.object({
  kind: z.literal('site'), id: placementId, placement_id: placementId, slug: componentSlug, name: componentName,
  bucket_id: z.never().optional(), sandbox_id: z.never().optional(), service_id: z.never().optional(),
  database_status: z.never().optional(), app: z.never().optional(),
})
export const siteComponent = z.discriminatedUnion('placement', [
  grouping.extend({ placement: z.literal('placed'), product_id: placementId, product: site }),
  grouping.extend({ placement: z.literal('missing'), product_id: z.never().optional(), product: z.never().optional() }),
])

export type UnplacedSite = z.infer<typeof unplacedSite>
export type SiteComponent = z.infer<typeof siteComponent>
export type PlacedSite = Extract<SiteComponent, { placement: 'placed' }>
export type SiteSummary = z.infer<typeof site>
