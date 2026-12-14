// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderHook, waitFor } from '@testing-library/react'
import { create } from '@everstack/client'
import { GetLicenseMonitorStatusResponseSchema } from '@everstack/proto/everstack/gateway/v1/gateway_pb'
import { describe, it, expect, vi } from 'vitest'
import { getLicenseStatus } from '@/server/license'
import { useLicenseStatus } from './use-license-status'

vi.mock('@/server/license', () => ({ getLicenseStatus: vi.fn(), refreshLicenseStatus: vi.fn() }))

describe('License usage coverage', () => {
  it('keeps unknown and measured zero distinct on the wire and ignores the empty Go clock', async () => {
    const now = { seconds: BigInt(Date.parse('2026-12-01T00:00:00Z') / 1000) }
    const responses = [
      create(GetLicenseMonitorStatusResponseSchema, {
        usage: { lastReset: now, unpricedModelCalls: 0n, unpricedCachedCalls: 3n },
      }),
      create(GetLicenseMonitorStatusResponseSchema, { usage: { lastReset: now } }),
      create(GetLicenseMonitorStatusResponseSchema, {
        usage: { lastReset: { seconds: -62135596800n } },
      }),
      create(GetLicenseMonitorStatusResponseSchema),
    ]
    for (const [i, data] of responses.entries()) {
      vi.mocked(getLicenseStatus).mockResolvedValueOnce(data)
      const queryClient = new QueryClient()
      const { result, unmount } = renderHook(() => useLicenseStatus({ enablePolling: false }), {
        wrapper: ({ children }) => (
          <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
        ),
      })
      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      const usage = result.current.data!.usage
      expect(usage.unpriced_model_calls).toBe(i === 0 ? 0 : undefined)
      expect(usage.unpriced_cached_calls).toBe(i === 0 ? 3 : undefined)
      expect(usage.last_reset).toBe(i < 2 ? '2026-12-01T00:00:00.000Z' : null)
      unmount()
      queryClient.clear()
    }
  })
})
