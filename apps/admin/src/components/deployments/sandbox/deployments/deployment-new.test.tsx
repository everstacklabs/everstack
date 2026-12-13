// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, expect, it, vi } from 'vitest'
import type { AppStatus, Release } from '@/server/sandbox-app'
import { DeploymentNew } from './deployment-new'

vi.mock('@iconify/react', () => ({ Icon: () => null }))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => '' }))
vi.mock('@/hooks/auth/use-permissions', () => ({ usePermissions: () => ({ can: () => true }) }))
vi.mock('../sandbox-context', () => ({
  useActiveInstance: () => ({ instance: { id: 'primary', name: 'shop', lifecycleState: 'running', status: 'running', sessionId: 'session' }, loading: false }),
  useSandboxContext: () => ({ instances: [{ id: 'spare', name: 'second', status: 'running' }] }),
}))
vi.mock('../ports-tab', () => ({ useDetectedPorts: () => ({ data: [{ port: 3030, process: 'Node' }] }) }))
// The picker has its own tests; here it is two buttons that pick what a
// person could: a private repository through an installation, and a public
// one the plan lets through without it.
vi.mock('@/components/github/repository-field', () => ({
  RepositoryPicker: ({ value, onChange, onUrlChange, privateRepos }: {
    value: string
    onChange: (picked: object) => void
    onUrlChange: (url: string) => void
    privateRepos: { allowed: boolean }
  }) => (
    <div>
      <output aria-label="Picked repository">{value}</output>
      <output aria-label="Private repositories">{privateRepos.allowed ? 'allowed' : 'locked'}</output>
      <button type="button" onClick={() => onChange({ fullName: 'acme/site', url: 'https://github.com/acme/site', installationId: privateRepos.allowed ? 42 : 0, accountId: 42, private: false, defaultBranch: 'main' })}>
        Pick acme/site
      </button>
      <button type="button" onClick={() => onUrlChange('https://github.com/else/public')}>Type a URL</button>
    </div>
  ),
  BranchPicker: ({ value, onChange }: { value: string; onChange: (ref: string) => void }) => (
    <input aria-label="Branch" value={value} onChange={(event) => onChange(event.target.value)} />
  ),
}))

// The checkbox measures itself; jsdom has no ResizeObserver.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

function release(over: Partial<Release>): Release {
  return { id: 'r', state: 'retired', detail: '', kind: 'github', repo: 'https://github.com/acme/site', ref: 'main', port: 3000, created_at: new Date().toISOString(), ...over }
}

function open(
  app: Partial<AppStatus> = {},
  capabilities: object = { enabled: true, managed_releases: true, private_repo_deploy: true },
  props: Partial<Parameters<typeof DeploymentNew>[0]> = {},
) {
  const posts: Record<string, unknown>[] = []
  const state: Partial<AppStatus> = { published: false, revision: 1, keep_running: false, ...app }
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url.endsWith('?capabilities=1')) return Response.json(capabilities)
      // One release by id, as the gateway serves it.
      const single = /\/app\/releases\/([^/?]+)$/.exec(url)
      if (single) {
        const found = (state.history ?? []).find((item) => item.id === decodeURIComponent(single[1]))
        return found ? Response.json(found) : Response.json({ error: 'release not found' }, { status: 404 })
      }
      if (init?.method === 'POST') {
        posts.push(JSON.parse(String(init.body)))
        return Response.json({ ...state, published: true, pending_release: 'r-new' })
      }
      return Response.json(state)
    }),
  )
  const onDone = vi.fn()
  const onCancel = vi.fn()
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <DeploymentNew sandboxId="primary" onDone={onDone} onCancel={onCancel} {...props} />
    </QueryClientProvider>,
  )
  return { posts, onDone, onCancel }
}

const deployButton = (name = 'Deploy') => screen.getByRole('button', { name }) as HTMLButtonElement
const confirm = () => fireEvent.click(screen.getByLabelText('Anyone with the URL can reach this app'))
const setPort = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } })

it('publishes a port that is already listening, once the public address is confirmed', async () => {
  const { posts, onDone } = open()
  fireEvent.click(await screen.findByRole('radio', { name: /Running port/ }))
  fireEvent.click(screen.getByRole('button', { name: /Node/ }))
  expect((screen.getByLabelText('HTTP port') as HTMLInputElement).value).toBe('3030')
  expect(deployButton().disabled).toBe(true)
  expect(screen.getByText('Confirm that the address is public.')).toBeTruthy()

  confirm()
  fireEvent.click(deployButton())
  await waitFor(() => expect(onDone).toHaveBeenCalledWith('r-new'))
  expect(posts).toEqual([{ public: true, port: 3030, health_path: '/', keep_running: false }])
})

it('deploys a repository through its installation, with the chosen replicas', async () => {
  const { posts } = open()
  fireEvent.click(await screen.findByRole('radio', { name: /GitHub repository/ }))
  expect(deployButton().disabled).toBe(true)
  expect(screen.getByText('Choose a repository.')).toBeTruthy()

  fireEvent.click(screen.getByRole('button', { name: 'Pick acme/site' }))
  expect((screen.getByLabelText('Branch') as HTMLInputElement).value).toBe('main')
  fireEvent.change(screen.getByLabelText('Build command (optional)'), { target: { value: 'npm ci' } })
  setPort('Unused port', '3000')
  fireEvent.click(screen.getByLabelText('Use second as a replica'))
  confirm()
  expect(screen.getByText('Deploys to this sandbox and 1 replica.')).toBeTruthy()
  fireEvent.click(deployButton())

  await waitFor(() => expect(posts).toHaveLength(1))
  expect(posts[0]).toEqual({
    public: true,
    port: 3000,
    health_path: '/',
    keep_running: true,
    source: { build: 'npm ci', start: 'npm start', repo: 'https://github.com/acme/site', ref: 'main', installation_id: 42, pool: ['spare'], minimum: 1, rpm: 600 },
  })
})

it('clones a public repository without an installation when the plan has no private repositories', async () => {
  const { posts } = open({}, { enabled: true, managed_releases: true, private_repo_deploy: false })
  fireEvent.click(await screen.findByRole('radio', { name: /GitHub repository/ }))
  expect(screen.getByLabelText('Private repositories').textContent).toBe('locked')
  fireEvent.click(screen.getByRole('button', { name: 'Pick acme/site' }))
  setPort('Unused port', '3000')
  confirm()
  fireEvent.click(deployButton())
  await waitFor(() => expect(posts).toHaveLength(1))
  const source = posts[0].source as Record<string, unknown>
  expect(source.repo).toBe('https://github.com/acme/site')
  // Any installation at all would trip the paid-plan check on the gateway.
  expect('installation_id' in source).toBe(false)
})

it('drops the installation when a URL is typed over a picked repository', async () => {
  const { posts } = open()
  fireEvent.click(await screen.findByRole('radio', { name: /GitHub repository/ }))
  fireEvent.click(screen.getByRole('button', { name: 'Pick acme/site' }))
  fireEvent.click(screen.getByRole('button', { name: 'Type a URL' }))
  setPort('Unused port', '3000')
  confirm()
  fireEvent.click(deployButton())
  await waitFor(() => expect(posts).toHaveLength(1))
  const source = posts[0].source as Record<string, unknown>
  expect(source.repo).toBe('https://github.com/else/public')
  expect('installation_id' in source).toBe(false)
})

it('starts a workspace command with a health check path', async () => {
  const { posts } = open()
  fireEvent.click(await screen.findByRole('radio', { name: /Workspace/ }))
  fireEvent.change(screen.getByLabelText(/^Start command/), { target: { value: 'node server.js' } })
  fireEvent.change(screen.getByLabelText('Health check path'), { target: { value: '/healthz' } })
  setPort('Unused port', '4000')
  confirm()
  fireEvent.click(deployButton())
  await waitFor(() => expect(posts).toHaveLength(1))
  expect(posts[0]).toEqual({ public: true, port: 4000, health_path: '/healthz', keep_running: true, source: { build: '', start: 'node server.js' } })
})

it('redeploys with the source, commands and replicas of the current release, on a port of its own', async () => {
  const live = release({ id: 'r1', state: 'live', installation_id: 42, commit_sha: 'a'.repeat(40), build: 'npm ci', start: 'node .', minimum: 2, rpm: 300 })
  const { posts } = open(
    { published: true, healthy: true, port: 3000, active_release: 'r1', history: [live], targets: [{ id: 'primary', ready: true, wanted: true, detail: '' }, { id: 'spare', ready: true, wanted: true, detail: '' }] },
    undefined,
    { fromId: 'r1' },
  )
  await screen.findByRole('heading', { name: 'Redeploy' })
  // A built release holds the route, so a running port is not offered.
  expect(screen.queryByRole('radio', { name: /Running port/ })).toBeNull()
  expect(screen.getByLabelText('Picked repository').textContent).toBe('https://github.com/acme/site')
  expect((screen.getByLabelText('Use second as a replica') as HTMLElement).getAttribute('aria-checked')).toBe('true')

  setPort('Unused port', '3000')
  confirm()
  expect(deployButton().disabled).toBe(true)
  expect(screen.getByText('Port 3000 is serving the current deployment. Choose an unused one.')).toBeTruthy()
  setPort('Unused port', '3001')
  fireEvent.click(deployButton())
  await waitFor(() => expect(posts).toHaveLength(1))
  expect(posts[0]).toEqual({
    public: true,
    port: 3001,
    health_path: '/',
    keep_running: true,
    source: { build: 'npm ci', start: 'node .', repo: 'https://github.com/acme/site', ref: 'main', installation_id: 42, pool: ['spare'], minimum: 2, rpm: 300 },
  })
})

it('rolls back to an earlier release by its id, asking only for a port', async () => {
  const old = release({ id: 'r1', state: 'retired', commit_sha: 'a'.repeat(40), commit_message: 'Add the pricing page', start: 'node .', port: 3000, live_at: new Date().toISOString() })
  const live = release({ id: 'r2', state: 'live', commit_sha: 'b'.repeat(40), port: 3001 })
  const { posts, onDone } = open({ published: true, healthy: true, port: 3001, active_release: 'r2', history: [live, old] }, undefined, { rollbackId: 'r1' })
  await screen.findByRole('heading', { name: 'Roll back' })
  expect(screen.getByText('Add the pricing page')).toBeTruthy()
  // The release's old port is free again, so it is offered.
  expect((screen.getByLabelText(/^Unused port/) as HTMLInputElement).value).toBe('3000')
  expect(deployButton('Roll back').disabled).toBe(true)
  confirm()
  fireEvent.click(deployButton('Roll back'))
  await waitFor(() => expect(onDone).toHaveBeenCalledWith('r-new'))
  expect(posts).toEqual([{ rollback: 'r1', public: true, port: 3000 }])
})

it('will not deploy while another deployment is in progress', async () => {
  open({ published: true, port: 3000, active_release: 'r1', pending_release: 'r2', history: [release({ id: 'r2', state: 'building' }), release({ id: 'r1', state: 'live' })] })
  await screen.findByRole('heading', { name: 'New deployment' })
  setPort('Unused port', '3001')
  confirm()
  expect(deployButton().disabled).toBe(true)
  expect(screen.getByText(/A deployment is in progress/)).toBeTruthy()
})

it('says so when the deployment to redeploy is not in the history', async () => {
  const { onCancel } = open({ history: [] }, undefined, { fromId: 'nope' })
  await screen.findByText("That deployment is not in this sandbox's history")
  fireEvent.click(screen.getByRole('button', { name: 'All deployments' }))
  expect(onCancel).toHaveBeenCalled()
})

it('says hosting is off instead of offering a form', async () => {
  open({}, { enabled: false })
  await screen.findByText('Deployments are not available here')
  expect(screen.queryByRole('button', { name: 'Deploy' })).toBeNull()
})

it('redeploys without the earlier installation once the plan has no private repositories', async () => {
  const live = release({ id: 'r1', state: 'live', installation_id: 42, commit_sha: 'a'.repeat(40), start: 'node .', minimum: 3 })
  const { posts } = open(
    { published: true, healthy: true, port: 3000, active_release: 'r1', history: [live] },
    { enabled: true, managed_releases: true, private_repo_deploy: false },
    { fromId: 'r1' },
  )
  await screen.findByRole('heading', { name: 'Redeploy' })
  expect(screen.getByText(/deploys only if the repository is public/)).toBeTruthy()
  setPort('Unused port', '3001')
  confirm()
  fireEvent.click(deployButton())
  await waitFor(() => expect(posts).toHaveLength(1))
  const source = posts[0].source as Record<string, unknown>
  expect('installation_id' in source).toBe(false)
  // The release asked for three running, but no replica is chosen now.
  expect(source).toMatchObject({ pool: [], minimum: 1 })
})
