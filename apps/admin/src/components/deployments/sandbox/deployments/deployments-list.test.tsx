// @vitest-environment jsdom
import { HostingRedesign } from '@/lib/hosting-redesign'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, expect, it, vi } from 'vitest'
import type { AppStatus, Release } from '@/server/sandbox-app'
import { DeploymentsList } from './deployments-list'

vi.mock('@iconify/react', () => ({ Icon: () => null }))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => '' }))
vi.mock('@/hooks/auth', () => ({
  useSession: () => ({ data: { user: { user: { id: 'u-me', email: 'me@example.com', name: 'Mira' } } } }),
  useCurrentWorkspace: () => ({ data: { id: 'w1' } }),
  useWorkspaceMembers: () => ({ data: [{ userId: 'u-sam', email: 'sam@example.com', name: 'Sam' }] }),
}))

// The table measures itself; jsdom has no ResizeObserver.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const at = (minutesAgo: number) => new Date(Date.now() - minutesAgo * 60_000).toISOString()
const sha = (letter: string) => letter.repeat(40)

function release(over: Partial<Release>): Release {
  return { id: 'r', state: 'retired', detail: '', kind: 'github', repo: 'https://github.com/acme/site', ref: 'main', port: 3000, created_at: at(1), ...over }
}

function show(app: Partial<AppStatus>, capabilities: object = { enabled: true, managed_releases: true, private_repo_deploy: true }, props: Partial<Parameters<typeof DeploymentsList>[0]> = {}, redesign = true) {
  const calls: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      calls.push(url)
      if (url.endsWith('?capabilities=1')) return Response.json(capabilities)
      return Response.json({ published: false, revision: 1, keep_running: false, ...app })
    }),
  )
  render(
    <QueryClientProvider client={new QueryClient()}>
      <HostingRedesign value={redesign}>
        <DeploymentsList sandboxId="sb1" query="" show={undefined} onClear={() => {}} {...props} />
      </HostingRedesign>
    </QueryClientProvider>,
  )
  return calls
}

it.each([true, undefined])('offers Variables in the application summary only on a capable gateway (%s)', async (variables) => {
  const onVariables = vi.fn()
  show({ active_release: 'r', published: true, history: [release({ state: 'live' })] }, { enabled: true, variables }, { onVariables })
  await screen.findByLabelText('Application status')
  const action = screen.queryByRole('button', { name: 'Variables' })
  if (!variables) return expect(action).toBeNull()
  fireEvent.click(action!)
  expect(onVariables).toHaveBeenCalledOnce()
})

it('lists deployments newest first with status, commit, branch, who, when and duration, and marks the current one', async () => {
  const calls = show({
    published: true,
    healthy: true,
    status: 'live',
    url: 'https://app-1.example.test',
    port: 3000,
    active_release: 'r2',
    history: [
      release({ id: 'r1', state: 'retired', commit_sha: sha('a'), commit_message: 'Add the pricing page', created_by: 'u-sam', created_at: at(90), live_at: at(89), finished_at: at(89), duration_ms: 61_000 }),
      release({ id: 'r3', state: 'failed', detail: 'Build failed. Check the build command and dependencies.', commit_sha: sha('c'), ref: 'feat/cart', created_by: 'u-gone', created_at: at(5), duration_ms: 12_000 }),
      release({ id: 'r2', state: 'live', commit_sha: sha('b'), commit_message: 'Fix the checkout total\n\nLonger body', created_by: 'u-me', created_at: at(30), duration_ms: 42_000 }),
    ],
  })
  await waitFor(() => expect(screen.getByText('Fix the checkout total')).toBeTruthy())
  expect(calls.some((url) => url.includes('limit=25'))).toBe(true)

  // The table draws rows as divs; each holds one status mark.
  const footerMark = screen.getByLabelText('Application status').querySelector('[data-status]')
  const rows = [...document.querySelectorAll('[data-status]')].filter((mark) => mark !== footerMark).map((mark) => mark.closest('.group') as HTMLElement)
  // Newest first, whatever order the page arrived in.
  expect(rows.map((row) => row.textContent)).toEqual([
    expect.stringContaining('ccccccc'),
    expect.stringContaining('bbbbbbb'),
    expect.stringContaining('aaaaaaa'),
  ])
  const [failed, current, retired] = rows
  expect(failed.querySelector('[data-status]')?.getAttribute('data-status')).toBe('failed')
  expect(failed.textContent).toContain('Build failed.')
  expect(failed.textContent).toContain('feat/cart')
  expect(failed.textContent).toContain('12s')

  expect(current.querySelector('[data-status]')?.getAttribute('data-status')).toBe('ready')
  expect(current.textContent).toContain('Current')
  expect(current.textContent).toContain('You')
  expect(current.textContent).toContain('42s')
  expect(current.textContent).toContain('main')

  expect(retired.querySelector('[data-status]')?.getAttribute('data-status')).toBe('retired')
  expect(retired.textContent).not.toContain('Current')
  expect(retired.textContent).toContain('Sam')
  expect(retired.textContent).toContain('1m 1s')

  // The sentence under the list says what the application is doing.
  const footer = screen.getByLabelText('Application status')
  expect(footer.querySelector('[data-status]')?.getAttribute('data-status')).toBe('live')
  expect(footer.textContent).toContain('app-1.example.test')
  expect(footer.textContent).toContain('3 deployments')
})

it('shows a deployment without a commit by what it is', async () => {
  show({
    published: true,
    active_release: 'p1',
    history: [
      release({ id: 'p1', state: 'live', kind: 'running_port', repo: undefined, ref: undefined, port: 3030 }),
      release({ id: 'w1', state: 'retired', kind: 'workspace', repo: undefined, ref: undefined, start: 'npm start', created_at: at(9), live_at: at(8), finished_at: at(8) }),
    ],
  })
  await waitFor(() => expect(screen.getByText('Running port')).toBeTruthy())
  expect(screen.getByText('port 3030')).toBeTruthy()
  expect(screen.getByText('Workspace')).toBeTruthy()
  expect(screen.getByText('npm start')).toBeTruthy()
})

it('narrows the list by search and status', async () => {
  show(
    {
      published: true,
      active_release: 'r2',
      history: [release({ id: 'r2', state: 'live', commit_sha: sha('b') }), release({ id: 'r3', state: 'failed', commit_sha: sha('c'), created_at: at(3) })],
    },
    undefined,
    { show: 'failed' },
  )
  await waitFor(() => expect(screen.getByText('ccccccc')).toBeTruthy())
  expect(screen.queryByText('bbbbbbb')).toBeNull()
  expect(screen.getByLabelText('Application status').textContent).toContain('1 of 2 shown')
})

it('says so when there are no deployments, or no hosting', async () => {
  show({}, undefined, { newAction: <button type="button">New deployment</button> })
  await waitFor(() => expect(screen.getByText('No deployments yet')).toBeTruthy())
  expect(screen.getByRole('button', { name: 'New deployment' })).toBeTruthy()
  cleanup()
  show({}, { enabled: false })
  await waitFor(() => expect(screen.getByText('Deployments are not available here')).toBeTruthy())
})

it.each(['status', 'release'])('identifies a worker marked only on the %s in history, search and status without advertising web targets', async (marker) => {
  show({
    published: true, active_release: 'r', healthy: true,
    worker: marker === 'status' || undefined,
    url: 'https://unused.example.test', domain: 'unused.example.test', port: 3030,
    targets: [{ id: 'sb1', ready: true, wanted: true, detail: '' }],
    history: [release({ state: 'live', worker: marker === 'release' || undefined, kind: 'workspace', repo: undefined, start: 'node jobs.js' })],
  }, { enabled: true, workers: true, variables: true }, { query: 'worker', onVariables: () => {} })
  await screen.findByText('node jobs.js')
  expect(screen.getByText('Worker')).toBeTruthy()
  expect(screen.getByText('Current')).toBeTruthy()
  const footer = screen.getByLabelText('Application status')
  expect(footer.textContent).toContain('Private worker')
  expect(footer.textContent).toContain('Live')
  expect(footer.textContent).not.toMatch(/3030|replica|unused\.example\.test/)
  expect(footer.querySelector('a')).toBeNull()
  expect(screen.getByRole('button', { name: 'Variables' })).toBeTruthy()
})

it('keeps the application address and HTTP summary when Hosting is off', async () => {
  show({
    published: true, active_release: 'r', worker: true, healthy: true,
    url: 'https://shop.example.test', port: 3030, history: [release({ state: 'live', worker: true })],
  }, { enabled: true, workers: true }, {}, false)
  const footer = await screen.findByLabelText('Application status')
  expect(footer.textContent).toContain('shop.example.test')
  expect(footer.textContent).toContain('3030')
  expect(document.body.textContent).not.toMatch(/worker/i)
})

it('keeps the original empty deployment instructions with worker support on the server', async () => {
  show({ worker: true, history: [] }, { enabled: true, workers: true }, {}, false)
  expect(await screen.findByText(/with the release that is serving traffic marked/)).toBeTruthy()
  expect(document.body.textContent).not.toMatch(/worker/i)
})
