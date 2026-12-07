import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/server/onboarding', () => ({ markOnboardingEvent: vi.fn() }))

import { reportTraceOpened, resetTraceOpenedReport } from './trace-opened'

beforeEach(() => resetTraceOpenedReport())

describe('reportTraceOpened', () => {
  it('reports once per page session', async () => {
    const mark = vi.fn().mockResolvedValue(undefined)
    await reportTraceOpened(mark)
    await reportTraceOpened(mark)
    await Promise.all([reportTraceOpened(mark), reportTraceOpened(mark)])
    expect(mark).toHaveBeenCalledTimes(1)
    expect(mark).toHaveBeenCalledWith('trace_opened')
  })

  it('tries again after a failed report, and never throws', async () => {
    const mark = vi.fn().mockRejectedValueOnce(new Error('offline')).mockResolvedValue(undefined)
    await expect(reportTraceOpened(mark)).resolves.toBeUndefined()
    await reportTraceOpened(mark)
    await reportTraceOpened(mark)
    expect(mark).toHaveBeenCalledTimes(2)
  })
})
