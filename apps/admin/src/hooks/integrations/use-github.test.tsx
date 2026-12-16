// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { setActiveOrgId } from '@/lib/active-org'
import { GitHubPickerScope, useGitHubBranches, useGitHubInstallations, useGitHubRepositorySearch } from './use-github'

const session = vi.hoisted(() => ({ org: 'shop', base: 'https://one.example.test', user: 'mira' }))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => session.base }))
vi.mock('@/hooks/auth/use-auth', () => ({
  useSession: () => ({ isSuccess: true, data: { authenticated: true, user: { organizations: [{ id: session.org }] } } }),
}))

afterEach(() => {
  cleanup()
  setActiveOrgId(null)
  vi.unstubAllGlobals()
})

function Picker() {
  const accounts = useGitHubInstallations()
  const repositories = useGitHubRepositorySearch(123, 'shop')
  const branches = useGitHubBranches(123, 'acme', 'shop')
  return <div>
    {accounts.data?.map((item) => <p key={item.installationId}>{item.accountLogin}</p>)}
    {repositories.repositories?.map((item) => <p key={item.id}>{item.name}</p>)}
    {branches.data?.map((item) => <p key={item.name}>{item.name}</p>)}
  </div>
}

it('scopes deployment picker reads and drops stale repository names when the gateway changes', async () => {
  const client = new QueryClient()
  const page = () => (
    <QueryClientProvider client={client}>
      <GitHubPickerScope.Provider value={JSON.stringify([session.base, session.org, session.user])}>
        <Picker />
      </GitHubPickerScope.Provider>
    </QueryClientProvider>
  )
  const fetch = vi.fn(async (url: string) => {
    if (url.endsWith('/ListGitHubInstallations')) return Response.json({ installations: [
      { accountLogin: 'acme', tenantId: 'shop', installationId: 123 },
      { accountLogin: 'foreign', tenantId: 'elsewhere', installationId: 456 },
    ] })
    if (url.endsWith('/ListGitHubRepositories')) return Response.json({ repositories: [{ id: 1, name: 'storefront' }], total: 1 })
    return Response.json({ branches: [{ name: 'main' }] })
  })
  vi.stubGlobal('fetch', fetch)
  setActiveOrgId(session.org)
  const { rerender } = render(page())
  await screen.findByText('acme')
  await screen.findByText('storefront')
  await screen.findByText('main')
  expect(screen.queryByText('foreign')).toBeNull()
  expect(fetch).toHaveBeenCalledTimes(3)
  for (const [, init] of vi.mocked(globalThis.fetch).mock.calls) {
    const headers = new Headers(init?.headers)
    expect(headers.get('x-org-id')).toBe('shop')
    expect(headers.get('x-tenant-id')).toBe('shop')
    expect(JSON.parse(String(init?.body)).tenantId).toBe('shop')
    expect(init?.signal).toBeTruthy()
  }
  fetch.mockImplementation(() => new Promise<Response>(() => {}))
  session.base = 'https://two.example.test'
  rerender(page())
  expect(screen.queryByText(/acme|storefront|main/)).toBeNull()
  expect(fetch).toHaveBeenCalledTimes(6)
  expect(fetch.mock.calls.slice(3).every(([url]) => url.startsWith(session.base + '/'))).toBe(true)
})
