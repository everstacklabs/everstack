// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, expect, it, vi } from 'vitest'
import type { AppStatus, Release } from '@/server/sandbox-app'
import { DeploymentDetail } from './deployment-detail'

vi.mock('@iconify/react', () => ({ Icon: () => null }))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => '' }))
vi.mock('@/hooks/auth/use-permissions', () => ({ usePermissions: () => ({ can: () => true }) }))
vi.mock('@/hooks/auth', () => ({
  useSession: () => ({ data: { user: { user: { id: 'u-me', email: 'me@example.com', name: 'Mira' } } } }),
  useCurrentWorkspace: () => ({ data: { id: 'w1' } }),
  useWorkspaceMembers: () => ({ data: [{ userId: 'u-sam', email: 'sam@example.com', name: 'Sam' }] }),
}))
vi.mock('../sandbox-context', () => ({
  useSandboxContext: () => ({ instances: [{ id: 'sb1', name: 'shop' }, { id: 'sb2', name: 'shop-2' }] }),
}))

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const at = (secondsAgo: number) => new Date(Date.now() - secondsAgo * 1000).toISOString()
const sha = (letter: string) => letter.repeat(40)

function release(over: Partial<Release>): Release {
  return { id: 'r', state: 'retired', detail: '', kind: 'github', repo: 'https://github.com/acme/site', ref: 'main', port: 3000, created_at: at(600), ...over }
}

function show(releaseId: string, app: Partial<AppStatus>) {
  vi.stubGlobal('fetch', vi.fn(async () => Response.json({ published: false, revision: 1, keep_running: false, ...app })))
  const onBack = vi.fn()
  const onRedeploy = vi.fn()
  const onRollBack = vi.fn()
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <DeploymentDetail sandboxId="sb1" releaseId={releaseId} onBack={onBack} onRedeploy={onRedeploy} onRollBack={onRollBack} />
    </QueryClientProvider>,
  )
  return { onBack, onRedeploy, onRollBack }
}

const stepStatuses = () =>
  [...within(screen.getByRole('list', { name: 'Steps' })).getAllByRole('listitem')].map(
    (item) => `${item.firstElementChild?.textContent}: ${item.querySelector('[data-status]')?.getAttribute('data-status')}`,
  )

const live = release({
  id: 'r2',
  state: 'live',
  installation_id: 42,
  commit_sha: sha('b'),
  commit_message: 'Fix the checkout total\n\nRounds once, at the end.',
  commit_author: 'Sam Doe',
  created_by: 'u-sam',
  build: 'npm ci && npm run build',
  start: 'node server.js',
  health_path: '/healthz',
  minimum: 2,
  rpm: 300,
  queued_at: at(600),
  checkout_at: at(598),
  build_at: at(590),
  readiness_at: at(560),
  live_at: at(555),
  duration_ms: 45_000,
})
const old = release({ id: 'r1', state: 'retired', commit_sha: sha('a'), commit_message: 'Add the pricing page', created_by: 'u-me', created_at: at(9000), live_at: at(8950), finished_at: at(555), start: 'node server.js' })

it('shows the current release: how it ended, its steps, its settings and the health of each replica', async () => {
  const { onRedeploy } = show('r2', {
    published: true,
    healthy: true,
    status: 'live',
    url: 'https://app-1.example.test',
    port: 3000,
    health_path: '/healthz',
    active_release: 'r2',
    history: [live, old],
    targets: [
      { id: 'sb1', ready: true, wanted: true, detail: '' },
      { id: 'sb2', ready: false, wanted: true, detail: 'Readiness check timed out' },
      { id: 'sb3', ready: false, wanted: false, detail: '' },
    ],
  })
  expect((await screen.findByRole('heading', { level: 1 })).textContent).toBe('Fix the checkout total')
  const header = screen.getByRole('banner')
  expect(header.querySelector('[data-status]')?.getAttribute('data-status')).toBe('ready')
  expect(within(header).getByText('Current')).toBeTruthy()
  expect(within(header).getByText('Sam')).toBeTruthy()
  expect(within(header).getByText('took 45s')).toBeTruthy()
  expect(within(header).getByRole('link', { name: 'bbbbbbb' }).getAttribute('href')).toBe(`https://github.com/acme/site/commit/${sha('b')}`)
  expect(within(header).getByRole('link', { name: 'Visit' }).getAttribute('href')).toBe('https://app-1.example.test')
  // The release serving traffic has nothing to roll back to itself.
  expect(within(header).queryByRole('button', { name: 'Roll back to this release' })).toBeNull()
  fireEvent.click(within(header).getByRole('button', { name: 'Redeploy' }))
  expect(onRedeploy).toHaveBeenCalledWith(expect.objectContaining({ id: 'r2' }))

  expect(stepStatuses()).toEqual(['Queued: succeeded', 'Checkout: succeeded', 'Build: succeeded', 'Readiness check: succeeded', 'Live: succeeded'])
  const build = screen.getByRole('region', { name: 'Build' })
  expect(within(build).getByText('npm ci && npm run build')).toBeTruthy()
  expect(within(build).getByText('node server.js')).toBeTruthy()
  // No output is stored, and the page says so rather than showing an empty log.
  expect(within(build).getByText(/Build output is not kept yet/)).toBeTruthy()

  const facts = screen.getByRole('region', { name: 'Release' })
  expect(within(facts).getByText(sha('b'))).toBeTruthy()
  expect(within(facts).getByText('Rounds once, at the end.')).toBeTruthy()
  expect(within(facts).getByText('by Sam Doe')).toBeTruthy()
  expect(within(facts).getByRole('link', { name: 'acme/site' })).toBeTruthy()
  expect(within(facts).getByText(/At least 2 running/)).toBeTruthy()

  const health = screen.getByRole('region', { name: 'Health' })
  const replicas = within(within(health).getByRole('list', { name: 'Replicas' })).getAllByRole('listitem')
  expect(replicas.map((item) => item.querySelector('[data-status]')?.getAttribute('data-status'))).toEqual(['healthy', 'unhealthy', 'stale'])
  expect(within(replicas[0]).getByText('shop')).toBeTruthy()
  expect(within(replicas[1]).getByText('Readiness check timed out')).toBeTruthy()
  expect(within(replicas[2]).getByText('Scaled down')).toBeTruthy()
})

it('shows where a failed deployment stopped and why', async () => {
  const failed = release({
    id: 'r3',
    state: 'failed',
    detail: 'Build failed. Check the build command and dependencies.',
    commit_sha: sha('c'),
    build: 'npm run build',
    start: 'npm start',
    created_at: at(120),
    queued_at: at(120),
    checkout_at: at(118),
    build_at: at(110),
    finished_at: at(98),
    duration_ms: 22_000,
  })
  show('r3', { published: true, healthy: true, url: 'https://app-1.example.test', port: 3000, active_release: 'r2', history: [failed, live] })
  await screen.findByRole('heading', { level: 1 })
  const header = screen.getByRole('banner')
  expect(header.querySelector('[data-status]')?.getAttribute('data-status')).toBe('failed')
  expect(within(header).queryByText('Current')).toBeNull()
  expect(within(header).queryByRole('link', { name: 'Visit' })).toBeNull()
  expect(within(header).queryByRole('button', { name: 'Roll back to this release' })).toBeNull()
  expect(stepStatuses()).toEqual(['Queued: succeeded', 'Checkout: succeeded', 'Build: failed', 'Readiness check: skipped', 'Live: skipped'])
  expect(screen.getByText('Build failed. Check the build command and dependencies.').className).toContain('text-danger')
  expect(within(screen.getByRole('region', { name: 'Health' })).getByText('This deployment never served traffic.')).toBeTruthy()
})

it('offers a rollback to an earlier release that went live', async () => {
  const { onRollBack } = show('r1', { published: true, healthy: true, url: 'https://app-1.example.test', port: 3000, active_release: 'r2', history: [live, old] })
  await screen.findByRole('heading', { level: 1, name: 'Add the pricing page' })
  const header = screen.getByRole('banner')
  expect(header.querySelector('[data-status]')?.getAttribute('data-status')).toBe('retired')
  expect(within(header).getByText('You')).toBeTruthy()
  fireEvent.click(within(header).getByRole('button', { name: 'Roll back to this release' }))
  expect(onRollBack).toHaveBeenCalledWith(expect.objectContaining({ id: 'r1' }))
  expect(within(screen.getByRole('region', { name: 'Health' })).getByText(/not serving traffic/)).toBeTruthy()
})

it('shows a published port without build steps, commands or a redeploy', async () => {
  const port = release({ id: 'p1', state: 'live', kind: 'running_port', repo: undefined, ref: undefined, port: 3030, created_by: 'u-me', live_at: at(590) })
  show('p1', { published: true, healthy: true, url: 'https://app-1.example.test', port: 3030, active_release: 'p1', history: [port] })
  expect((await screen.findByRole('heading', { level: 1 })).textContent).toBe('Port 3030')
  expect(stepStatuses()).toEqual(['Queued: succeeded', 'Checkout: skipped', 'Build: skipped', 'Readiness check: succeeded', 'Live: succeeded'])
  expect(screen.getByText(/A running port is published as it is/)).toBeTruthy()
  expect(screen.queryByText(/Build output is not kept yet/)).toBeNull()
  expect(screen.queryByRole('button', { name: 'Redeploy' })).toBeNull()
})

it('says so when the deployment is not in the history', async () => {
  const { onBack } = show('nope', { published: true, port: 3000, active_release: 'r2', history: [live] })
  await screen.findByText("That deployment is not in this sandbox's history")
  fireEvent.click(screen.getByRole('button', { name: 'All deployments' }))
  expect(onBack).toHaveBeenCalled()
})
