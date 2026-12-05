import { toast } from '@everstack/ui/components'
import { cleanErrorMessage } from '@/lib/feature-gate-error'

/** Alert limits are plan refusals, so preserve the server's explanation. */
export function showAlertPlanError(
  error: unknown,
  operation: 'rule' | 'target',
): boolean {
  if (!error || typeof error !== 'object') return false
  const code = (error as { code?: unknown }).code
  const expected = operation === 'rule' ? 8 : 9
  const name =
    operation === 'rule' ? 'resource_exhausted' : 'failed_precondition'
  if (code !== expected && code !== name) return false
  const raw = (error as { rawMessage?: unknown }).rawMessage
  toast.error(typeof raw === 'string' ? raw : cleanErrorMessage(error), {
    description: (
      <a href="/settings/billing" className="underline underline-offset-2">
        See plans
      </a>
    ),
  })
  return true
}
