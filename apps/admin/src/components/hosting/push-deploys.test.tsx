// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { setActiveOrgId } from '@/lib/active-org'
import type { AppDetail } from './app-detail'
import { PushDeploys } from './push-deploys'

vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => 'https://instance.test' }))
vi.mock('@iconify/react', () => ({ Icon: () => null }))
vi.mock('@/hooks/integrations/use-github', () => ({
  useGitHubInstallations: () => ({ data: [{ installationId: 7, accountLogin: 'acme', accountType: 'Organization' }] }),
  useGitHubRepositorySearch: () => ({ repositories: [{ id: '9007199254740993', fullName: 'acme/site', private: false, defaultBranch: 'main' }], total: 1 }),
  useGitHubBranches: () => ({ data: [{ name: 'main' }, { name: 'Team/Prod' }] }),
}))

const live = {
  enabled: false, revision: 0, can_edit: true, instance_id: 'instance-a', app_name: 'Shop', project_name: 'Checkout',
  project_id: 'project', environment_id: 'production', placement_id: 'placement', active_release_id: 'live',
  settings_digest: 'a'.repeat(64), full_name: 'acme/site', branch: 'main', port: 3000, other_port: 0,
  build: 'npm ci', start: 'npm start', variable_names: ['PRIVATE_KEY'], service_ids: ['orders'],
}

function show(settings: typeof live & { enabled_by?: string; enabled_at?: string } = live, writeStatus = 200) {
  const writes: RequestInit[] = []
  const transport = vi.fn(async (url: string, init: RequestInit) => {
    expect(url).toBe('https://instance.test/v1/hosting/apps/web/push-deploy')
    expect(init.cache).toBe('no-store')
    expect(init.credentials).toBe('include')
    expect(init.headers).toMatchObject({ 'x-org-id': 'org-a' })
    if (init.method === 'PUT') {
      writes.push(init)
      if (writeStatus !== 200) return Response.json({ error: 'internal diagnostic' }, { status: writeStatus })
      settings = { ...settings, revision: settings.revision + 1, enabled: !settings.enabled }
    }
    return Response.json(settings)
  })
  vi.stubGlobal('fetch', transport)
  const client = new QueryClient()
  const detail = { node: { id: 'web' }, app: { active_release: 'live' }, edit: true, history: { releases: [] } } as unknown as AppDetail
  render(<QueryClientProvider client={client}><PushDeploys detail={detail} actor={(id) => id === 'user-7' ? { name: 'Taylor' } : undefined} /></QueryClientProvider>)
  return { writes, transport }
}

beforeEach(() => {
  setActiveOrgId('org-a')
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
})
afterEach(() => {
  cleanup()
  setActiveOrgId(null)
  vi.unstubAllGlobals()
})

const toggle = () => screen.findByRole<HTMLInputElement>('checkbox', { name: 'Deploy again on every push to main' })

it('requires a selected repository and fresh confirmation for the reviewed live release', async () => {
  const { writes } = show()
  const box = await toggle()
  expect(box.checked).toBe(false)
  fireEvent.click(box)
  const submit = screen.getByRole<HTMLButtonElement>('button', { name: 'Approve deployments' })
  expect(submit.disabled).toBe(true)
  for (const text of ['Checkout / Production / Shop', 'Instance instance-a', 'npm ci', 'npm start', 'PRIVATE_KEY', 'orders']) {
    expect(screen.getByText(text)).toBeTruthy()
  }
  expect(screen.queryByText('not-for-display')).toBeNull()
  fireEvent.click(screen.getByRole('combobox', { name: 'Repository' }))
  fireEvent.click(screen.getByRole('option', { name: /acme\/\s*site/ }))
  const consent = screen.getByRole<HTMLInputElement>('checkbox', { name: /I approve future Production/ })
  fireEvent.click(consent)
  expect(submit.disabled).toBe(false)
  const port = screen.getByRole('textbox', { name: /Second port/ })
  fireEvent.change(port, { target: { value: '8080' } })
  expect(submit.disabled).toBe(true)
  fireEvent.change(port, { target: { value: '4000' } })
  expect(consent.checked).toBe(false)
  expect(writes).toHaveLength(0)
  fireEvent.click(consent)
  fireEvent.click(submit)
  await waitFor(() => expect(box.checked).toBe(true))
  expect(writes).toHaveLength(1)
  expect(JSON.parse(String(writes[0].body))).toEqual({
    enabled: true, expected_revision: 0, placement_id: 'placement', expected_active_release_id: 'live',
    settings_digest: live.settings_digest, installation_id: '7', repository_id: '9007199254740993',
    branch: 'main', port: 3000, other_port: 4000, confirm_production: true,
  })
})

it('turns off with only the expected revision and shows a stale write safely', async () => {
  const { writes } = show({ ...live, enabled: true, revision: 7 }, 409)
  fireEvent.click(await toggle())
  fireEvent.click(screen.getByRole('button', { name: 'Turn off' }))
  const alert = await screen.findByRole('alert')
  expect(alert.textContent).toContain('Reload and review')
  expect(alert.textContent).not.toContain('internal diagnostic')
  expect(JSON.parse(String(writes[0].body))).toEqual({ enabled: false, expected_revision: 7 })
})

it('keeps read-only settings visible without exposing an edit action', async () => {
  const { writes } = show({ ...live, enabled: true, can_edit: false, enabled_by: 'user-7', enabled_at: '2026-12-16T00:00:00Z' })
  expect((await toggle()).disabled).toBe(true)
  expect(screen.getByText(/Approved .* by Taylor/)).toBeTruthy()
  expect(screen.queryByText('Review settings')).toBeNull()
  expect(writes).toHaveLength(0)
})
