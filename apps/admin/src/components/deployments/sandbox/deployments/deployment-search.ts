import { z } from 'zod'

// The router writes validated search back to the address bar. Leave the
// original values alone until the active instance has opted in.
const selection = z.object({
  worker: z.union([z.boolean(), z.enum(['true', 'false']).transform((value) => value === 'true')]).optional().catch(undefined),
  database: z.string().uuid().toLowerCase().optional().catch(undefined),
})

export function deploymentSelection(search: unknown, redesign: boolean) {
  return redesign ? selection.parse(search) : {}
}
