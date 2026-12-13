import { z } from 'zod'

// Admin parses URLSearchParams as plain strings. Cloud and in-app
// transitions may already provide typed values. "false" must stay false.
export const optionalFlag = z
  .union([z.boolean(), z.literal('true'), z.literal('false')])
  .transform((v) => v === true || v === 'true')
  .optional()
  .catch(undefined)

export const optionalPage = z.coerce
  .number()
  .int()
  .positive()
  .max(2147483647)
  .optional()
  .catch(undefined)
