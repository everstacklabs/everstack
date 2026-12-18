// "Open the trace" is the one onboarding step only the console can see, so
// the console reports it. At most once per page session: the server latches
// the milestone on the first report. A failed report is forgotten, so the
// next trace opened tries again.
import { markOnboardingEvent } from '@/server/onboarding'

let reported = false

export async function reportTraceOpened(
  mark: (event: 'trace_opened') => Promise<void> = markOnboardingEvent,
): Promise<void> {
  if (reported) return
  reported = true
  try {
    await mark('trace_opened')
  } catch {
    reported = false
  }
}

// Test seam.
export function resetTraceOpenedReport(): void {
  reported = false
}
