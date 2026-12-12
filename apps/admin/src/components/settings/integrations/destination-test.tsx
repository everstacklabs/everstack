// Sending a test to a destination: only on an explicit click (it can page
// real people), with the provider's answer kept on screen.
import { Iconify } from '@everstack/ui/icons'
import { useTestNotificationTarget } from '@/hooks/observability/use-alerts'
import { cleanErrorMessage } from '@/lib/feature-gate-error'
import { NotificationTargetType } from '@/server/alerts'
import { cn } from '@/lib/utils'
import { ago } from './parts'

export type TestResult = { ok: boolean; message: string; at: Date }

/** A test of the saved destination, by its id. */
export function useSendTest(targetId: string, onResult: (r: TestResult) => void) {
  const tester = useTestNotificationTarget()
  return {
    pending: tester.isPending,
    send: () =>
      tester.mutate(targetId, {
        onSuccess: (r) => onResult({ ok: r.success, message: r.message, at: new Date() }),
        onError: (e) => onResult({ ok: false, message: cleanErrorMessage(e), at: new Date() }),
      }),
  }
}

export function TestResultLine({ result, kind }: { result?: TestResult; kind: string }) {
  if (!result) return null
  return (
    <p role="status" className={cn('flex items-start gap-1.5 text-xs', result.ok ? 'text-brand-main-200' : 'text-danger')}>
      <Iconify.Icon icon={result.ok ? 'lucide:check' : 'lucide:triangle-alert'} aria-hidden className="mt-px size-3.5 shrink-0" />
      <span>
        {result.ok ? `${kind} accepted the test ${ago(result.at)}.` : `${kind} rejected the test.`}
        {!result.ok && result.message && <span data-ph-mask=""> {result.message}</span>}
      </span>
    </p>
  )
}

export function testEffect(type: number): string {
  if (type === NotificationTargetType.PAGERDUTY) return 'Opens and resolves a test incident'
  if (type === NotificationTargetType.EMAIL) return 'Emails every recipient now'
  return 'Posts a test message now'
}

