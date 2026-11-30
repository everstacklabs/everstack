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
  ApiKeyLocalSpendSchema,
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
function setup(
  canManage = true,
  billing?: ReturnType<typeof billingFixture>,
  key = existing,
) {
  const client = {
    listApiKeys: vi.fn().mockResolvedValue({ apiKeys: [key] }),
    createApiKey: vi.fn().mockResolvedValue({
      apiKey: create(ApiKeySchema, {
        ...existing,
        hash: 'one-time-test-secret',
      }),
    }),
    updateApiKey: vi.fn().mockResolvedValue({ apiKey: existing }),
    deleteApiKey: vi.fn().mockResolvedValue({ success: true }),
  }
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={cache}>
      <ApiKeysPage
        client={client as never}
        canManage={canManage}
        billing={billing as never}
        organizationId={billing ? 'org-a' : undefined}
      />
    </QueryClientProvider>,
  )
  return client
}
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

describe('Self-hosted key spend controls', () => {
  const key = create(ApiKeySchema, {
    ...existing,
    localSpend: create(ApiKeyLocalSpendSchema, {
      available: true,
      limits: { dailyMicros: 10_000_000n, monthlyMicros: 20_000_000n },
      today: { spentMicros: 4_000_000n, pendingMicros: 6_000_000n },
      month: {
        spentMicros: 4_000_000n,
        pendingMicros: 6_000_000n,
        inputTokens: 100n,
        outputTokens: 50n,
        attempts: 3n,
      },
    }),
  })
  it('includes pending estimates in exhaustion and updates only the selected local window', async () => {
    const client = setup(true, undefined, key)
    fireEvent.click(await screen.findByRole('button', { name: 'Details' }))
    expect(
      await screen.findByText('Exhausted. New inference requests are blocked.'),
    ).toBeTruthy()
    expect(screen.getByText(/Pending estimates:/)).toBeTruthy()
    expect(screen.getByText(/100 input tokens/)).toBeTruthy()
    expect(screen.queryByText(/requires the Build plan/)).toBeNull()
    fireEvent.change(
    )
    fireEvent.change(
      screen.getByRole('spinbutton', { name: 'USD spend limit' }),
      { target: { value: '15.25' } },
    )
    fireEvent.click(screen.getByRole('button', { name: 'Update limit' }))
    await waitFor(() =>
      expect(client.updateApiKey).toHaveBeenCalledWith({
        id: 'key-a',
        localSpendLimits: { dailyMicros: 15_250_000n },
      }),
    )
  })
  it('removes one window without resetting usage or the other cap', async () => {
    const client = setup(true, undefined, key)
    fireEvent.click(await screen.findByRole('button', { name: 'Details' }))
    fireEvent.click(screen.getAllByRole('button', { name: 'Remove' })[0]!)
    await waitFor(() =>
      expect(client.updateApiKey).toHaveBeenCalledWith({
        id: 'key-a',
        localSpendLimits: { dailyMicros: 0n },
      }),
    )
  })
  it('keeps metadata usable when the local spend store is unavailable', async () => {
    setup(
      true,
      undefined,
      create(ApiKeySchema, {
        ...existing,
        localSpend: create(ApiKeyLocalSpendSchema, { available: false }),
      }),
    )
    fireEvent.click(await screen.findByRole('button', { name: 'Details' }))
    expect(
      await screen.findByText('Spending information is unavailable.'),
    ).toBeTruthy()
    expect(
      screen.getByRole('button', { name: 'Save permissions' }),
    ).toBeTruthy()
    expect(
      screen.queryByRole('spinbutton', { name: 'USD spend limit' }),
    ).toBeNull()
    expect(screen.queryByText('$0.00')).toBeNull()
  })
  it('keeps local usage visible to members without mutation controls', async () => {
    const client = setup(false, undefined, key)
    fireEvent.click(await screen.findByRole('button', { name: 'Details' }))
    expect(await screen.findByText(/100 input tokens/)).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Remove' })).toBeNull()
    expect(
      screen.queryByRole('spinbutton', { name: 'USD spend limit' }),
    ).toBeNull()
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
