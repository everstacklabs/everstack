// @vitest-environment jsdom
import { HostingRedesign } from '@/lib/hosting-redesign'
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, expect, it, vi } from 'vitest'
import type { AppStatus, Release, ReleaseLogLine } from '@/server/sandbox-app'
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

type Stub = {
  /** Releases the gateway serves one at a time but that are not on the first page of history. */
  older?: Release[]
  redesign?: boolean
  /** What the release's commands printed. */
  lines?: ReleaseLogLine[]
}

/** The gateway: the application, one release by id, and a release's output. */
function show(releaseId: string, app: Partial<AppStatus>, { older = [], lines = [], redesign = true }: Stub = {}) {
  const asked: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      asked.push(url)
      const single = /\/app\/releases\/([^/?]+)(\/logs)?/.exec(url)
      if (!single) return Response.json({ published: false, revision: 1, keep_running: false, ...app })
      if (single[2]) {
        const after = new URL(url, 'http://gateway.test').searchParams.get('after')
        const rest = after ? lines.slice(lines.findIndex((line) => line.cursor === after) + 1) : lines
        return Response.json({ lines: rest, next_cursor: rest[rest.length - 1]?.cursor ?? after ?? '0', has_more: false })
      }
      const found = [...(app.history ?? []), ...older].find((item) => item.id === decodeURIComponent(single[1]))
      return found ? Response.json(found) : Response.json({ error: 'release not found' }, { status: 404 })
    }),
  )
  const onBack = vi.fn()
  const onRedeploy = vi.fn()
  const onRollBack = vi.fn()
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <HostingRedesign value={redesign}>
        <DeploymentDetail sandboxId="sb1" releaseId={releaseId} onBack={onBack} onRedeploy={onRedeploy} onRollBack={onRollBack} />
      </HostingRedesign>
    </QueryClientProvider>,
  )
  return { onBack, onRedeploy, onRollBack, asked }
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
  variable_changes: ['DATABASE_URL', 'LOG_LEVEL'],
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
  // A finished deployment with nothing kept says so rather than showing an empty log.
  expect(await within(build).findByText('No build output')).toBeTruthy()

  const facts = screen.getByRole('region', { name: 'Release' })
  expect(within(facts).getByText('Changed variables')).toBeTruthy()
  expect(within(facts).getByText('DATABASE_URL, LOG_LEVEL')).toBeTruthy()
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
  expect(screen.queryByRole('log', { name: 'Build output' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Redeploy' })).toBeNull()
})

it('says so when the gateway has no such deployment', async () => {
  const { onBack } = show('nope', { published: true, port: 3000, active_release: 'r2', history: [live] })
  await screen.findByText("That deployment is not in this sandbox's history")
  fireEvent.click(screen.getByRole('button', { name: 'All deployments' }))
  expect(onBack).toHaveBeenCalled()
})

it('reads a deployment that is not on the first page of history on its own', async () => {
  const buried = release({ id: 'r0', state: 'retired', commit_sha: sha('d'), commit_message: 'Start the project', created_at: at(90_000), live_at: at(89_000), finished_at: at(9000), start: 'node server.js' })
  const { asked } = show('r0', { published: true, healthy: true, port: 3000, active_release: 'r2', history: [live] }, { older: [buried] })
  await screen.findByRole('heading', { level: 1, name: 'Start the project' })
  expect(asked.some((url) => url.endsWith('/app/releases/r0'))).toBe(true)
  // No walk through older pages of history to find it.
  expect(asked.some((url) => url.includes('cursor='))).toBe(false)
})

it('shows what the checkout, build and start printed, under the step that printed it', async () => {
  const line = (n: number, phase: string, text: string): ReleaseLogLine => ({ cursor: `v1:${n}`, phase, timestamp: at(600 - n), text })
  const lines = [line(1, 'checkout', 'Checked out ' + sha('b')), line(2, 'build', 'added 212 packages in 9s'), line(3, 'build', 'vite v6.0.1 building for production...'), line(4, 'start', 'listening on :3000')]
  show('r2', { published: true, healthy: true, port: 3000, active_release: 'r2', history: [live] }, { lines })
  const output = await screen.findByRole('log', { name: 'Build output' })
  await within(output).findByText('listening on :3000')
  expect([...output.querySelectorAll('section')].map((part) => `${part.getAttribute('aria-label')}: ${part.querySelectorAll('li').length}`)).toEqual(['Checkout: 1', 'Build: 2', 'Start: 1'])
  expect(screen.getByText('4 lines')).toBeTruthy()
  // A finished deployment is read once, not followed.
  expect(screen.queryByText('Following')).toBeNull()
})

it('follows the output of a deployment that is still building', async () => {
  const building = release({ id: 'r4', state: 'building', commit_sha: sha('e'), build: 'npm run build', start: 'npm start', created_at: at(20), queued_at: at(20), started_at: at(19), checkout_at: at(19), build_at: at(15) })
  show('r4', { published: true, healthy: true, port: 3000, active_release: 'r2', pending_release: 'r4', history: [building, live] }, { lines: [{ cursor: 'v1:1', phase: 'build', timestamp: at(10), text: 'npm warn deprecated' }] })
  const output = await screen.findByRole('log', { name: 'Build output' })
  await within(output).findByText('npm warn deprecated')
  expect(screen.getByText('Following')).toBeTruthy()
})

it('offers another try when the gateway was too busy to start the deployment', async () => {
  const busy = release({
    id: 'r5',
    state: 'failed',
    detail: 'Too many deployments are running on this gateway; try again shortly',
    start: 'npm start',
    created_at: at(60),
    queued_at: at(60),
    checkout_at: at(58),
    finished_at: at(40),
  })
  const { onRedeploy } = show('r5', { published: true, healthy: true, port: 3000, active_release: 'r2', history: [busy, live] })
  const note = await screen.findByText(/Too many deployments were running on this gateway/)
  // Nothing is wrong with the deployment itself, so the note is not an error.
  expect(note.className).not.toContain('text-danger')
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(onRedeploy).toHaveBeenCalledWith(expect.objectContaining({ id: 'r5' }))
})

it('names the sandboxes a release was placed on', async () => {
  const scaled = { ...live, pool: ['sb2'], machines: ['sb1', 'sb2'] }
  show('r2', { published: true, healthy: true, port: 3000, active_release: 'r2', history: [scaled] })
  const placement = within(await screen.findByRole('list', { name: 'Placement' })).getAllByRole('listitem')
  expect(placement.map((item) => item.textContent)).toEqual(['shopsb1', 'shop-2sb2'])
})

it('shows process health for a private worker and hides stale HTTP and replica fields', async () => {
  const { onRedeploy } = show(live.id, {
    published: true, worker: true, healthy: true, active_release: live.id,
    url: 'https://unused.example.test', domain: 'unused.example.test', port: 3030,
    targets: [{ id: 'sb1', ready: true, wanted: true, detail: '' }],
    history: [{ ...live, worker: true, machines: ['sb1', 'sb2'], start: 'node jobs.js' }],
  })
  await screen.findByText('Private worker')
  expect(screen.getByText('Worker process')).toBeTruthy()
  expect(screen.getByText('Healthy')).toBeTruthy()
  expect(screen.getByText('Process check')).toBeTruthy()
  expect(screen.getByText('node jobs.js')).toBeTruthy()
  expect(screen.queryByRole('link', { name: 'Visit' })).toBeNull()
  expect(screen.queryByRole('list', { name: 'Replicas' })).toBeNull()
  expect(document.body.textContent).not.toMatch(/unused\.example\.test|Health check|Port|Scaling|Placed on/)
  fireEvent.click(screen.getByRole('button', { name: 'Redeploy' }))
  expect(onRedeploy).toHaveBeenCalledWith(expect.objectContaining({ id: live.id, worker: true }))
})

it('keeps rollback available on a retired private worker without referring to traffic', async () => {
  const { onRollBack } = show(old.id, { worker: true, history: [{ ...old, worker: true, port: 0 }] })
  fireEvent.click(await screen.findByRole('button', { name: 'Roll back to this release' }))
  expect(onRollBack).toHaveBeenCalledWith(expect.objectContaining({ id: old.id, worker: true }))
  expect(screen.getByText(/Process health is available/)).toBeTruthy()
  expect(document.body.textContent).not.toMatch(/serving traffic|Port/)
})

it('keeps the release endpoint, visit action and HTTP health steps when Hosting is off', async () => {
  show(live.id, {
    published: true, worker: true, healthy: true, active_release: live.id,
    url: 'https://shop.example.test', history: [{ ...live, worker: true }],
  }, { redesign: false })
  expect((await screen.findByRole('link', { name: 'Visit' })).getAttribute('href')).toBe('https://shop.example.test')
  expect(screen.getByText('Port')).toBeTruthy()
  expect(screen.getByText('Application')).toBeTruthy()
  expect(document.body.textContent).not.toMatch(/Private worker|Worker process|Process check/)
})
