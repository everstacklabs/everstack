// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { Code, ConnectError } from '@everstack/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { DataRetentionPage } from './data-retention-page'

const getDataRetention = vi.fn()
const updateDataRetention = vi.fn()

// The generated module pulls in descriptors the page never uses; only the
// scope enum matters here.
const DataRetentionScope = { ORGANIZATION: 1, INSTANCE: 2 } as const
vi.mock('@everstack/proto/everstack/config/v1/config_service_pb', () => ({
  DataRetentionScope: { ORGANIZATION: 1, INSTANCE: 2 },
}))
// The real loader fetches icons asynchronously and calls back after jsdom is
// torn down, which fails the run even when every assertion passes.
vi.mock('@iconify/react', () => ({ Icon: () => null }))
vi.mock('@/server/gateway-config', () => ({
  getDataRetention: () => getDataRetention(),
  updateDataRetention: (...args: unknown[]) => updateDataRetention(...args),
}))
const cloudManaged = vi.fn(() => false)
vi.mock('@/lib/cloud-mode', () => ({
  isCloudManaged: () => cloudManaged(),
  getCloudOrganizationUrl: (path: string, slug?: string) =>
    `https://cloud.test/${slug}/${path}`,
}))
vi.mock('@/hooks/auth', () => ({
  useSession: () => ({
    isLoading: false,
    data: { user: { organizations: [{ id: 'org-1', name: 'Acme', slug: 'acme' }] } },
  }),
}))

function policy(
  overrides: Partial<{
    organizationOn: boolean
    instanceOn: boolean
    canManage: boolean
  }> = {},
) {
  const organizationOn = overrides.organizationOn ?? false
  const instanceOn = overrides.instanceOn ?? false
  return {
    organizationId: 'org-1',
    instanceId: 'instance-1',
    organization: { zeroDataRetention: organizationOn, version: 3n },
    instance: { zeroDataRetention: instanceOn, version: 0n },
    effectiveZeroDataRetention: organizationOn || instanceOn,
    canManage: overrides.canManage ?? true,
  }
}

function renderPage() {
  const client = new QueryClient({
    defaultOptions: { queries: { retryDelay: 0 } },
  })
  return render(
    <QueryClientProvider client={client}>
      <DataRetentionPage />
    </QueryClientProvider>,
  )
}

describe('DataRetentionPage', () => {
  beforeEach(() => {
    getDataRetention.mockReset()
    updateDataRetention.mockReset()
    cloudManaged.mockReturnValue(false)
  })
  afterEach(cleanup)

  it('explains a permission error instead of offering a pointless retry', async () => {
    getDataRetention.mockRejectedValue(
      new ConnectError('membership required', Code.PermissionDenied),
    )
    renderPage()

    expect(
      await screen.findByText('You don’t have access to data policies'),
    ).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull()
    expect(getDataRetention).toHaveBeenCalledTimes(1)
  })

  it('offers a retry when the policy service is unavailable', async () => {
    getDataRetention.mockRejectedValue(
      new ConnectError('unavailable', Code.Unavailable),
    )
    renderPage()

    expect(
      await screen.findByText('Couldn’t load data policies'),
    ).toBeTruthy()
    getDataRetention.mockResolvedValue(policy())
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('Standard retention')).toBeTruthy()
  })

  it('asks for confirmation before turning the policy on', async () => {
    getDataRetention.mockResolvedValue(policy())
    updateDataRetention.mockResolvedValue(policy({ organizationOn: true }))
    renderPage()

    fireEvent.click(await screen.findByLabelText('Whole organization'))
    expect(updateDataRetention).not.toHaveBeenCalled()
    expect(
      screen.getByText('Turn on zero data retention for Acme?'),
    ).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: 'Turn on' }))
    expect(
      await screen.findByText('Zero data retention is on for this instance'),
    ).toBeTruthy()
    expect(updateDataRetention).toHaveBeenCalledWith(
      DataRetentionScope.ORGANIZATION,
      true,
      3n,
    )
    expect(
      screen.getByText('Already covered by the organization policy'),
    ).toBeTruthy()
  })

  it('keeps the dialog open with the reason when a save fails', async () => {
    getDataRetention.mockResolvedValue(policy())
    updateDataRetention.mockRejectedValue(
      new ConnectError('changed', Code.Aborted),
    )
    renderPage()

    fireEvent.click(await screen.findByLabelText('This instance'))
    fireEvent.click(screen.getByRole('button', { name: 'Turn on' }))

    expect(await screen.findByText(/were changed somewhere else/)).toBeTruthy()
    expect(
      screen.getByText('Turn on zero data retention for this instance?'),
    ).toBeTruthy()
  })

  it('keeps the loaded policy on screen when a refresh fails', async () => {
    getDataRetention.mockResolvedValueOnce(policy())
    getDataRetention.mockRejectedValue(
      new ConnectError('unavailable', Code.Unavailable),
    )
    updateDataRetention.mockRejectedValue(
      new ConnectError('unavailable', Code.Unavailable),
    )
    renderPage()

    fireEvent.click(await screen.findByLabelText('Whole organization'))
    fireEvent.click(screen.getByRole('button', { name: 'Turn on' }))

    expect(await screen.findByText(/Couldn’t refresh/)).toBeTruthy()
    expect(screen.getByText(/may not have been saved/)).toBeTruthy()
    expect(screen.getByText('Standard retention')).toBeTruthy()
    expect(
      screen.queryByText('Couldn’t load data policies'),
    ).toBeNull()
  })

  it('shows the policy read-only to members who are not owners', async () => {
    getDataRetention.mockResolvedValue(policy({ canManage: false }))
    renderPage()

    const toggle = (await screen.findByLabelText(
      'Whole organization',
    )) as HTMLButtonElement
    expect(toggle.disabled).toBe(true)
    expect(
      screen.getByText('Only an organization owner can change these settings.'),
    ).toBeTruthy()
  })

  it('shows the organization policy read-only on a cloud instance, with a link to manage it', async () => {
    cloudManaged.mockReturnValue(true)
    getDataRetention.mockResolvedValue(policy({ organizationOn: true }))
    renderPage()

    await screen.findByText('Zero data retention is on for this instance')
    // The organization policy is changed in the cloud app, not here.
    expect(screen.queryByRole('switch', { name: 'Whole organization' })).toBeNull()
    expect(
      screen.getByRole('link', { name: /Manage/ }).getAttribute('href'),
    ).toBe('https://cloud.test/acme/settings/data-policies')
    // The instance's own policy is still managed on this page.
    const instance = screen.getByLabelText('This instance') as HTMLButtonElement
    expect(instance.disabled).toBe(false)
    fireEvent.click(instance)
    expect(
      screen.getByText('Turn on zero data retention for this instance?'),
    ).toBeTruthy()
  })

  it('keeps both switches on a self-hosted instance', async () => {
    getDataRetention.mockResolvedValue(policy())
    renderPage()

    expect(await screen.findByLabelText('Whole organization')).toBeTruthy()
    expect(screen.getByLabelText('This instance')).toBeTruthy()
    expect(screen.queryByRole('link', { name: /Manage/ })).toBeNull()
  })
})
