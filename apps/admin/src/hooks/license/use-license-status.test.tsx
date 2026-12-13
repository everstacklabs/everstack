// @vitest-environment jsdom
import { create } from '@everstack/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, renderHook } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import {
  GetLicenseMonitorStatusResponseSchema,
  RefreshLicenseMonitorResponseSchema,
} from '@everstack/proto/everstack/gateway/v1/gateway_pb'
import { getLicenseStatus, refreshLicenseStatus } from '@/server/license'
import {
  licenseKeys,
  useRefreshLicense,
  type NormalizedLicenseStatus,
} from './use-license-status'

vi.mock('@/server/license', () => ({
  getLicenseStatus: vi.fn(),
  refreshLicenseStatus: vi.fn(),
}))

afterEach(() => {
  cleanup()
  vi.resetAllMocks()
})

it('rechecks omitted grants on older gateways and drops a revoked evaluation grant', async () => {
  const client = new QueryClient()
  const { result } = renderHook(() => useRefreshLicense(), {
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  })
  const refresh = () =>
    act(async () => {
      await result.current.mutateAsync()
    })
  const cached = () =>
    client.getQueryData<NormalizedLicenseStatus>(licenseKeys.status())
      ?.availableFeatures
  const grant = { evaluations: { name: 'Evaluations', status: 'released' } }
  vi.mocked(refreshLicenseStatus)
    .mockResolvedValueOnce(
      create(RefreshLicenseMonitorResponseSchema, { availableFeatures: grant }),
    )
    .mockResolvedValue(create(RefreshLicenseMonitorResponseSchema))
  vi.mocked(getLicenseStatus)
    .mockResolvedValueOnce(
      create(GetLicenseMonitorStatusResponseSchema, {
        availableFeatures: grant,
      }),
    )
    .mockResolvedValueOnce(create(GetLicenseMonitorStatusResponseSchema))
  await refresh()
  expect(cached()?.evaluations?.name).toBe('Evaluations')
  expect(getLicenseStatus).not.toHaveBeenCalled()
  await refresh()
  expect(cached()?.evaluations?.name).toBe('Evaluations')
  await refresh()
  expect(cached()).toEqual({})
  expect(getLicenseStatus).toHaveBeenCalledTimes(2)
  client.clear()
})
