// @vitest-environment jsdom
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
  act,
} from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { create } from '@everstack/client'
import {
  ApiKeySchema,
  ApiKeyLocalSpendSchema,
  ApiKeyPermissionMode,
} from '@everstack/proto/everstack/api_key/v1/api_key_pb'
import {
  ApiKeysPage,
  ApiKeysTopbarActions,
  useApiKeysTopbar,
} from '@everstack/admin-core'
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
const keyWith = (permissions: {
  mode: ApiKeyPermissionMode
  scopes?: string[]
}) =>
  create(ApiKeySchema, {
    id: 'key-a',
    name: 'Production',
    sensitiveId: 'sk-...1234',
    requestsMonth: 7n,
    permissions,
  })
function setup(
  canManage = true,
  billing?: ReturnType<typeof billingFixture>,
  key = existing,
  renderSummary?: React.ComponentProps<typeof ApiKeysPage>['renderSummary'],
  organizationSpendLimitsEnforced?: boolean,
) {
  const client = {
    listApiKeys: vi.fn().mockResolvedValue({ apiKeys: [key], organizationSpendLimitsEnforced }),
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
      {/* Both apps render these in their top bar, outside the page. */}
      <ApiKeysTopbarActions canManage={canManage} />
      <ApiKeysPage
        client={client as never}
        canManage={canManage}
        renderSummary={renderSummary}
        billing={billing as never}
        organizationId={billing ? 'org-a' : undefined}
      />
    </QueryClientProvider>,
  )
  return client
}
afterEach(() => {
  cleanup()
  useApiKeysTopbar.getState().setSearch('')
})
const profile = (name: string) =>
  within(screen.getByRole('radiogroup', { name: 'Permission profile' })).getByRole(
    'radio',
    { name: new RegExp(`^${name}`) },
  )
const access = (resource: string, level: 'None' | 'Read' | 'Write') =>
  within(
    screen.getByRole('radiogroup', { name: `${resource} access` }),
  ).getByRole('radio', { name: level })
describe('API key top bar controls', () => {
  it('opens the form for a Create click made before the page mounted', async () => {
    useApiKeysTopbar.getState().requestCreate()
    setup()
    expect(await screen.findByRole('button', { name: 'Create key' })).toBeTruthy()
    expect(useApiKeysTopbar.getState().createPending).toBe(false)
  })
  it('filters the list from the top bar search', async () => {
    setup()
    await screen.findByText('Production')
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search API keys' }), {
      target: { value: 'nothing-matches' },
    })
    expect(await screen.findByText('No matching API keys.')).toBeTruthy()
    expect(screen.queryByText('Production')).toBeNull()
  })
})
describe('API key permission matrix', () => {
  it('keeps evaluation and review reads out of a customised Read only preset', async () => {
    const client = setup()
    fireEvent.click(await screen.findByRole('button', { name: 'Details' }))
    for (const label of ['Evaluations', 'Review queues']) {
      expect(access(label, 'None').getAttribute('aria-checked')).toBe('true')
      expect(access(label, 'Write').hasAttribute('disabled')).toBe(true)
    }
    fireEvent.click(access('Agents', 'None'))
    fireEvent.click(screen.getByRole('button', { name: 'Save permissions' }))
    await waitFor(() => expect(client.updateApiKey).toHaveBeenCalled())
    const { scopes } = client.updateApiKey.mock.calls[0]![0].permissions
    expect(scopes).toContain('models.read')
    expect(scopes).not.toContain('evals.read')
    expect(scopes).not.toContain('annotations.read')
  })
  it('grants only the two selected read scopes for review quality', async () => {
    const client = setup()
    fireEvent.click(await screen.findByRole('button', { name: 'Details' }))
    fireEvent.click(profile('Restricted'))
    fireEvent.click(access('Review queues', 'Read'))
    expect(access('Evaluations', 'None').getAttribute('aria-checked')).toBe('true')
    fireEvent.click(access('Evaluations', 'Read'))
    expect(access('Evaluation checks', 'None').getAttribute('aria-checked')).toBe('true')
    fireEvent.click(screen.getByRole('button', { name: 'Save permissions' }))
    await waitFor(() => expect(client.updateApiKey).toHaveBeenCalled())
    expect(client.updateApiKey.mock.calls[0]![0].permissions).toEqual({
      mode: ApiKeyPermissionMode.RESTRICTED,
      scopes: ['annotations.read', 'evals.read'],
    })
  })
  it('starts a Restricted copy of the preset when one row is changed', async () => {
    const client = setup(
      true,
      undefined,
      keyWith({ mode: ApiKeyPermissionMode.ALL }),
    )
    fireEvent.click(await screen.findByRole('button', { name: 'Details' }))
    expect(access('Agents', 'Write').getAttribute('aria-checked')).toBe('true')
    fireEvent.click(access('Sandboxes', 'Read'))
    expect(profile('Restricted').getAttribute('aria-checked')).toBe('true')
    fireEvent.click(screen.getByRole('button', { name: 'Save permissions' }))
    await waitFor(() => expect(client.updateApiKey).toHaveBeenCalled())
    const { scopes, mode } = client.updateApiKey.mock.calls[0]![0].permissions
    expect(mode).toBe(ApiKeyPermissionMode.RESTRICTED)
    expect(scopes).toContain('agents.write')
    expect(scopes).toContain('inference.write')
    expect(scopes).toContain('sandboxes.read')
    expect(scopes).not.toContain('sandboxes.write')
    // The gateway rejects scopes a resource does not support.
    expect(scopes).not.toContain('inference.read')
    expect(scopes).not.toContain('models.write')
  })
  it('grants read with write, and never widens an untouched write-only grant', async () => {
    const client = setup(
      true,
      undefined,
      keyWith({
          mode: ApiKeyPermissionMode.RESTRICTED,
          scopes: ['observability.write'],
        }),
    )
    fireEvent.click(await screen.findByRole('button', { name: 'Details' }))
    expect(screen.getByText('Write without read')).toBeTruthy()
    fireEvent.click(access('Agents', 'Write'))
    fireEvent.click(screen.getByRole('button', { name: 'Save permissions' }))
    await waitFor(() =>
      expect(client.updateApiKey).toHaveBeenCalledWith({
        id: 'key-a',
        name: 'Production',
        permissions: {
          mode: ApiKeyPermissionMode.RESTRICTED,
          scopes: ['observability.write', 'agents.read', 'agents.write'],
        },
      }),
    )
  })
  it('keeps grants when the current profile is selected again, and moves with arrow keys', async () => {
    const client = setup(
      true,
      undefined,
      keyWith({
          mode: ApiKeyPermissionMode.RESTRICTED,
          scopes: ['inference.write'],
        }),
    )
    fireEvent.click(await screen.findByRole('button', { name: 'Details' }))
    fireEvent.click(profile('Restricted'))
    const none = access('Agents', 'None')
    none.focus()
    fireEvent.keyDown(none, { key: 'ArrowRight' })
    expect(document.activeElement).toBe(access('Agents', 'Read'))
    fireEvent.click(screen.getByRole('button', { name: 'Save permissions' }))
    await waitFor(() =>
      expect(client.updateApiKey).toHaveBeenCalledWith({
        id: 'key-a',
        name: 'Production',
        permissions: {
          mode: ApiKeyPermissionMode.RESTRICTED,
          scopes: ['inference.write', 'agents.read'],
        },
      }),
    )
  })
  it('sends no individual scopes for presets', async () => {
    const client = setup()
    fireEvent.click(await screen.findByRole('button', { name: 'Details' }))
    fireEvent.click(profile('All'))
    fireEvent.click(screen.getByRole('button', { name: 'Save permissions' }))
    await waitFor(() =>
      expect(client.updateApiKey).toHaveBeenCalledWith({
        id: 'key-a',
        name: 'Production',
        permissions: { mode: ApiKeyPermissionMode.ALL, scopes: [] },
      }),
    )
  })
})
describe('API key controls', () => {
  it('edits explicit permissions and never enables writes for Read Only', async () => {
    const client = setup()
    fireEvent.click(await screen.findByRole('button', { name: 'Details' }))
    expect(profile('Read only').getAttribute('aria-checked')).toBe('true')
    // Read only never shows inference as granted.
    expect(access('Inference', 'None').getAttribute('aria-checked')).toBe('true')
    fireEvent.click(profile('Restricted'))
    fireEvent.click(access('Inference', 'Write'))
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
    // A stray create request (e.g. a stale top bar) must not open the form.
    act(() => useApiKeysTopbar.getState().requestCreate())
    expect(screen.queryByRole('button', { name: 'Create key' })).toBeNull()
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
      await screen.findByText(/Pending requests have reserved the remaining budget/),
    ).toBeTruthy()
    expect(screen.getByText(/Pending estimates:/)).toBeTruthy()
    expect(screen.getByText(/100 input tokens/)).toBeTruthy()
    expect(screen.queryByText(/requires the Build plan/)).toBeNull()
    fireEvent.click(
      within(
        screen.getByRole('radiogroup', { name: 'Spend limit window' }),
      ).getByRole('radio', { name: 'Daily' }),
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
  it('shows pending reservations without presenting them as settled spend', async () => {
    const billing = billingFixture()
    billing.getSpendStatus.mockResolvedValue(create(GetSpendStatusResponseSchema, {
      apiKeyLimitsAvailable: true,
      apiKeys: [{ apiKeyId: 'key-a', month: { spentMicros: 4_500_000n, pendingMicros: 500_000n } }],
    }))
    setup(true, billing, existing, undefined, false)
    fireEvent.click(await screen.findByRole('button', { name: 'Details' }))
    expect(await screen.findByText(/Organization limits are monitored/)).toBeTruthy()
    expect(screen.getAllByText('$4.50').length).toBeGreaterThan(0)
    expect(screen.getByText(/Pending estimates.*\$0.50 this month/)).toBeTruthy()
    expect(screen.getByText(/Pending requests have reserved the remaining budget/)).toBeTruthy()
    expect(screen.queryByText(/Exhausted/)).toBeNull()
  })
  it('shows enforcement only when the gateway confirms it',async () => {
    setup(true,billingFixture(),existing,undefined,true)
    fireEvent.click(await screen.findByRole('button',{name:'Details'}))
    expect(await screen.findByText(/Organization limits can block/)).toBeTruthy()
  })
  it('keeps exhausted usage visible and always saves a blocking key budget', async () => {
    const billing = billingFixture()
    setup(true, billing)
    fireEvent.click(await screen.findByRole('button', { name: 'Details' }))
    expect(
      await screen.findByText('Exhausted. New inference requests are blocked.'),
    ).toBeTruthy()
    expect(screen.getByText(/1,000 input tokens/)).toBeTruthy()
    fireEvent.click(
      within(
        screen.getByRole('radiogroup', { name: 'Spend limit window' }),
      ).getByRole('radio', { name: 'Daily' }),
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
describe('API key expiry', () => {
  const at = (ms: number) => ({ seconds: BigInt(Math.floor(ms / 1000)), nanos: 0 })
  const expiringKey = (ms: number) =>
    create(ApiKeySchema, {
      id: 'key-a',
      name: 'Production',
      sensitiveId: 'sk-...1234',
      requestsMonth: 7n,
      permissions: { mode: ApiKeyPermissionMode.READ_ONLY },
      expiresAt: at(ms),
    })
  const openCreate = async () => {
    fireEvent.click(await screen.findByRole('button', { name: 'Create API key' }))
    fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'CI' } })
  }
  const expiryOption = (label: string) =>
    within(screen.getByRole('radiogroup', { name: 'Expiration' })).getByRole('radio', {
      name: label,
    })
  it('creates keys that never expire by default', async () => {
    const client = setup()
    await openCreate()
    expect(expiryOption('Never').getAttribute('aria-checked')).toBe('true')
    fireEvent.click(screen.getByRole('button', { name: 'Create key' }))
    await waitFor(() => expect(client.createApiKey).toHaveBeenCalled())
    expect(client.createApiKey.mock.calls[0][0].expiresAt).toBeUndefined()
    expect(await screen.findByText('This key never expires.')).toBeTruthy()
  })
  it('sends a preset expiry counted from creation', async () => {
    const client = setup()
    await openCreate()
    fireEvent.click(expiryOption('30 days'))
    const before = Date.now()
    fireEvent.click(screen.getByRole('button', { name: 'Create key' }))
    await waitFor(() => expect(client.createApiKey).toHaveBeenCalled())
    const seconds = Number(client.createApiKey.mock.calls[0][0].expiresAt.seconds)
    const days = (seconds * 1000 - before) / 86_400_000
    expect(days).toBeGreaterThan(29.99)
    expect(days).toBeLessThan(30.01)
  })
  it('prevents choosing a past custom date in the calendar', async () => {
    const client = setup()
    await openCreate()
    fireEvent.click(expiryOption('Custom'))
    fireEvent.click(screen.getByRole('button', { name: 'Expiration date' }))
    const today = new Date()
    const shown = new Date(Date.now() + 60 * 86_400_000)
    const months = (shown.getFullYear() - today.getFullYear()) * 12 + shown.getMonth() - today.getMonth()
    for (let i = 0; i < months; i++) fireEvent.click(screen.getByRole('button', { name: 'Go to the Previous Month' }))
    const todayButton = document.querySelector<HTMLButtonElement>('button[data-today="true"]')
    expect(todayButton).not.toBeNull()
    expect(todayButton!.disabled).toBe(true)
    expect(client.createApiKey).not.toHaveBeenCalled()
  })
  it('warns when the gateway drops the requested expiry', async () => {
    const client = setup()
    // An older gateway returns the key without the expiry it never stored.
    await openCreate()
    fireEvent.click(expiryOption('7 days'))
    fireEvent.click(screen.getByRole('button', { name: 'Create key' }))
    await waitFor(() => expect(client.createApiKey).toHaveBeenCalled())
    expect(
      await screen.findByText(/does not support key expiry yet/),
    ).toBeTruthy()
  })
  it('marks expired keys and leaves them out of the active count', async () => {
    setup(
      true,
      undefined,
      expiringKey(Date.now() - 60_000),
    )
    expect(await screen.findByText('Expired')).toBeTruthy()
    expect(screen.getByText('1 expired')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Details' }))
    expect(
      (await screen.findAllByRole('alert')).some((el) =>
        /Requests with this key are refused/.test(el.textContent ?? ''),
      ),
    ).toBe(true)
  })
  it('shows a key that expires soon', async () => {
    setup(
      true,
      undefined,
      expiringKey(Date.now() + 3 * 86_400_000),
    )
    expect(await screen.findByText('in 3d')).toBeTruthy()
  })
})

it('replaces duplicate count and stat bands with the supplied summary and preserves usage', async () => {
  const summary = vi.fn(({ count, active, calls }) => <p>{count}, {active} active, {calls} calls</p>)
  setup(true, undefined, existing, summary)
  expect(await screen.findByText('1 key, 1 active, 7 calls')).toBeTruthy()
  expect(screen.queryByText('Active keys')).toBeNull()
  expect(screen.queryByText('Showing')).toBeNull()
  expect(screen.getByRole('button', { name: 'Details' })).toBeTruthy()
})
