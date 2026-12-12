// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { ConfigureProviderSheet } from './configure-provider-sheet'

const save = vi.fn()
const getStatus = vi.fn()
vi.mock('@/hooks/vault/use-providers', () => ({
  useProvider: () => ({ data: { provider: getStatus() } }),
  useConfigureProvider: () => ({ mutateAsync: save }),
  providerKeys: { all: ['providers'] },
}))
vi.mock('@/hooks/vault/use-provider-api-keys', () => ({
  useProviderAPIKeys: () => ({
    isSuccess: true,
    data: {
      keys: [{ id: 'stored', keyName: 'Named key', keyMasked: '••••', source: 'manual', weight: 1, isActive: true }],
    },
  }),
  useAddProviderAPIKey: () => ({}),
  useUpdateAPIKeyWeight: () => ({}),
  useToggleAPIKey: () => ({}),
  useDeleteProviderAPIKey: () => ({}),
}))
vi.mock('@/hooks/use-model-discovery', () => ({ useCustomModels: () => ({ data: { models: [] } }) }))
vi.mock('./model-discovery-dialog', () => ({ ModelDiscoveryDialog: () => null }))

const catalog = {
  displayName: 'OpenAI',
  baseUrl: 'https://api.example.test/v1',
  models: ['first', 'chosen'].map((name) => ({
    name,
    displayName: name.toUpperCase(),
    status: 'stable',
    variants: [],
    parameters: [],
    capabilities: [],
    inputModalities: [],
  })),
}
function mount(configured = false) {
  getStatus.mockReturnValue({
    catalog,
    isActive: configured,
    configuration: configured
      ? {
          id: 'saved',
          enabledModels: ['first', 'chosen', 'unlisted'],
          customSettings: { other: 'keep', default_alias: 'chosen' },
        }
      : undefined,
  })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ConfigureProviderSheet providerName="openai" open onOpenChange={() => {}} />
    </QueryClientProvider>,
  )
}
beforeEach(() => {
  save.mockReset().mockResolvedValue({})
  vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  )
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})
const click = (name: string) => fireEvent.click(screen.getByRole('button', { name }))
const fill = (name: string, value: string) => fireEvent.change(screen.getByLabelText(name), { target: { value } })

it('waits for an explicit model before creating a connection and saves the initial key once', async () => {
  mount()
  fill('API key', 'fixture-value')
  click('Choose models')
  expect(save).not.toHaveBeenCalled()
  expect(screen.getAllByRole('checkbox', { checked: false })).toHaveLength(2)
  const chosen = screen.getByRole('checkbox', { name: /CHOSEN/ })
  expect(chosen.getAttribute('data-slot')).toBe('checkbox')
  fireEvent.click(screen.getByText('chosen'))
  expect(screen.getByRole('checkbox', { checked: true })).toBe(chosen)
  click('Connect provider')
  await waitFor(() => expect(save).toHaveBeenCalledOnce())
  expect(save).toHaveBeenCalledWith(
    expect.objectContaining({
      apiKeyName: 'Primary',
      apiKey: 'fixture-value',
      enabledModels: ['chosen'],
      customSettings: { default_alias: 'chosen' },
    }),
  )
})

it('preserves unrelated settings and hidden model IDs when deselecting a filtered result', async () => {
  mount(true)
  fireEvent.click(screen.getByRole('tab', { name: /Models/ }))
  fill('Search models', 'first')
  click('Deselect shown')
  click('Save changes')
  await waitFor(() => expect(save).toHaveBeenCalledOnce())
  const [payload] = save.mock.calls[0]
  expect(payload).not.toHaveProperty('apiKey')
  expect(payload.enabledModels).toEqual(['chosen', 'unlisted'])
  expect(payload.customSettings).toEqual({ other: 'keep', default_alias: 'chosen' })
})

it('blocks sending stored keys to a changed endpoint and confirms before discarding the draft', () => {
  mount(true)
  fill('API endpoint', 'https://other.example.test/v1')
  expect(screen.getByText(/Stored keys cannot move/)).toBeTruthy()
  expect((screen.getByRole('button', { name: 'Save changes' }) as HTMLButtonElement).disabled).toBe(true)
  click('Cancel')
  expect(screen.getByText('Discard unsaved changes?')).toBeTruthy()
  expect(save).not.toHaveBeenCalled()
})
