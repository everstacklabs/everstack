// @vitest-environment jsdom
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { create } from '@everstack/client'
import {
  ApiKeySchema,
  ApiKeyPermissionMode,
} from '@everstack/proto/everstack/api_key/v1/api_key_pb'
import { ApiKeysPage } from '@everstack/admin-core'
import {
  GetSpendStatusResponseSchema,
  GetSpendLimitsResponseSchema,
  SpendBasis,
  SpendLimitType,
  SpendLimitPeriod,
  SpendLimitAction,
} from '@everstack/proto/everstack/billing/v1/billing_pb'

const existing = create(ApiKeySchema, {
  id: 'key-a',
  name: 'Production',
  sensitiveId: 'sk-...1234',
  requestsMonth: 7n,
  permissions: { mode: ApiKeyPermissionMode.READ_ONLY },
})
afterEach(cleanup)
describe('API key controls', () => {
  it('edits explicit permissions and never enables writes for Read Only', async () => {
    const client = setup()
    fireEvent.click(await screen.findByRole('button', { name: 'Details' }))
    expect(
      (
        screen.getByRole('combobox', {
          name: 'Permission profile',
        }) as HTMLSelectElement
      ).value,
    ).toBe(String(ApiKeyPermissionMode.READ_ONLY))
    fireEvent.change(
      screen.getByRole('combobox', { name: 'Permission profile' }),
      { target: { value: String(ApiKeyPermissionMode.RESTRICTED) } },
    )
    fireEvent.click(screen.getByRole('checkbox', { name: 'Inference: write' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save permissions' }))
    await waitFor(() =>
      expect(client.updateApiKey).toHaveBeenCalledWith({
        id: 'key-a',
        name: 'Production',
        permissions: {
          mode: ApiKeyPermissionMode.RESTRICTED,
          scopes: ['inference.write'],
        },
      }),
    )
  })
  it('shows new secrets once and clears them when the dialog closes', async () => {
    setup()
    fireEvent.click(
      await screen.findByRole('button', { name: 'Create API key' }),
    )
    fireEvent.change(screen.getByLabelText('Name'), {
      target: { value: 'Worker' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Create key' }))
    expect(await screen.findByText('one-time-test-secret')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Done' }))
    await waitFor(() =>
      expect(screen.queryByText('one-time-test-secret')).toBeNull(),
    )
    fireEvent.click(screen.getByRole('button', { name: 'Details' }))
    expect(screen.queryByText('one-time-test-secret')).toBeNull()
  })
  it('allows members to inspect usage without exposing edit or revoke actions', async () => {
    const client = setup(false)
    await screen.findByText('Production')
    expect(screen.queryByRole('button', { name: 'Create API key' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Details' }))
    expect(
      screen.queryByRole('button', { name: 'Save permissions' }),
    ).toBeNull()
    expect(screen.queryByRole('button', { name: 'Revoke key' })).toBeNull()
    expect(client.updateApiKey).not.toHaveBeenCalled()
  })
})

function billingFixture(available = true) {
  return {
    getSpendStatus: vi.fn().mockResolvedValue(
      create(GetSpendStatusResponseSchema, {
        apiKeyLimitsAvailable: available,
        apiKeys: [
          {
            apiKeyId: 'key-a',
            month: {
              spentMicros: 5_000_000n,
              inputTokens: 1000n,
              outputTokens: 500n,
              attempts: 4n,
            },
          },
        ],
      }),
    ),
    getSpendLimits: vi.fn().mockResolvedValue(
      create(GetSpendLimitsResponseSchema, {
        spendLimits: [
          {
            id: 'limit-a',
            apiKeyId: 'key-a',
            enabled: true,
            actionOnExceed: SpendLimitAction.BLOCK,
            limitAmount: 5,
            period: SpendLimitPeriod.MONTHLY,
            basis: SpendBasis.ALL_INFERENCE,
          },
        ],
      }),
    ),
    setSpendLimit: vi.fn().mockResolvedValue({}),
    deleteSpendLimit: vi.fn().mockResolvedValue({}),
  }
}
describe('API key spend controls', () => {
  it('keeps exhausted usage visible and always saves a blocking key budget', async () => {
    const billing = billingFixture()
    setup(true, billing)
    fireEvent.click(await screen.findByRole('button', { name: 'Details' }))
    expect(
      await screen.findByText('Exhausted. New inference requests are blocked.'),
    ).toBeTruthy()
    expect(screen.getByText(/1,000 input tokens/)).toBeTruthy()
    fireEvent.change(
    )
    fireEvent.change(
      screen.getByRole('spinbutton', { name: 'USD spend limit' }),
      { target: { value: '10' } },
    )
    fireEvent.click(screen.getByRole('button', { name: 'Set limit' }))
    await waitFor(() =>
      expect(billing.setSpendLimit).toHaveBeenCalledWith({
        organizationId: 'org-a',
        apiKeyId: 'key-a',
        apiKeyName: 'Production',
        basis: SpendBasis.ALL_INFERENCE,
        limitType: SpendLimitType.ESTIMATED_COST,
        actionOnExceed: SpendLimitAction.BLOCK,
        period: SpendLimitPeriod.DAILY,
        limitAmount: 10,
        enabled: true,
      }),
    )
  })
  it('keeps controls closed until deployment readiness is reported', async () => {
    setup(true, billingFixture(false))
    fireEvent.click(await screen.findByRole('button', { name: 'Details' }))
    expect(
      await screen.findByText('Exhausted. New inference requests are blocked.'),
    ).toBeTruthy()
    expect(
      screen.queryByRole('spinbutton', { name: 'USD spend limit' }),
    ).toBeNull()
  })
})
