// @vitest-environment jsdom
import { HostingRedesign } from '@/lib/hosting-redesign'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, expect, it, vi } from 'vitest'
import type { AppStatus, AppVariables, Release } from '@/server/sandbox-app'
import { DeploymentNew } from './deployment-new'

vi.mock('@iconify/react', () => ({ Icon: () => null }))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => '' }))
vi.mock('@tanstack/react-router', async (actual) => ({
  ...await actual<typeof import('@tanstack/react-router')>(),
  Link: ({ children }: { children: string }) => <a>{children}</a>,
}))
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

const databaseId = 'faf17982-fd5b-456f-9d4b-7a674127deee'

function open(
  app: Partial<AppStatus> = {},
  capabilities: object = { enabled: true, managed_releases: true, private_repo_deploy: true },
  props: Partial<Parameters<typeof DeploymentNew>[0]> = {},
  variables: AppVariables = { version: '', variables: [] },
  redesign = true,
) {
  const posts: Record<string, unknown>[] = []
  const state: Partial<AppStatus> = { published: false, revision: 1, keep_running: false, ...app }
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url.endsWith('?capabilities=1')) return Response.json(capabilities)
      if (url.endsWith('/app-services')) return Response.json({
        services: [{ id: databaseId, name: 'orders', kind: 'postgres', status: 'ready', linked_apps: [], password: 'must-never-copy' }],
        limit: 2, storage_gib: 2, can_link: true,
      })
      if (url.endsWith('/app/variables')) return Response.json(variables)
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
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const form = (enabled: boolean) => (
    <QueryClientProvider client={client}>
      <HostingRedesign value={enabled}>
        <DeploymentNew sandboxId="primary" onDone={onDone} onCancel={onCancel} {...props} />
      </HostingRedesign>
    </QueryClientProvider>
  )
  const { rerender } = render(form(redesign))
  return { posts, onDone, onCancel, client, setRedesign: (enabled: boolean) => rerender(form(enabled)) }
}

const deployButton = (name = 'Deploy') => screen.getByRole('button', { name }) as HTMLButtonElement
const confirm = () => fireEvent.click(screen.getByLabelText('Anyone with the URL can reach this app'))
const changeField = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } })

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
  expect(screen.queryByRole('heading', { name: 'Variables' })).toBeNull()
  expect(vi.mocked(fetch).mock.calls.some(([url]) => String(url).endsWith('/app/variables'))).toBe(false)
  expect(deployButton().disabled).toBe(true)
  expect(screen.getByText('Choose a repository.')).toBeTruthy()

  fireEvent.click(screen.getByRole('button', { name: 'Pick acme/site' }))
  expect((screen.getByLabelText('Branch') as HTMLInputElement).value).toBe('main')
  fireEvent.change(screen.getByLabelText('Build command (optional)'), { target: { value: 'npm ci' } })
  changeField('Unused port', '3000')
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
  changeField('Unused port', '3000')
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
  changeField('Unused port', '3000')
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
  changeField('Unused port', '4000')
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

  changeField('Unused port', '3000')
  confirm()
  expect(deployButton().disabled).toBe(true)
  expect(screen.getByText('Port 3000 is serving the current deployment. Choose an unused one.')).toBeTruthy()
  changeField('Unused port', '3001')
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
  changeField('Unused port', '3001')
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
  changeField('Unused port', '3001')
  confirm()
  fireEvent.click(deployButton())
  await waitFor(() => expect(posts).toHaveLength(1))
  const source = posts[0].source as Record<string, unknown>
  expect('installation_id' in source).toBe(false)
  // The release asked for three running, but no replica is chosen now.
  expect(source).toMatchObject({ pool: [], minimum: 1 })
})

const supported = { enabled: true, managed_releases: true, variables: true }
const configured: AppVariables = { version: 'v7', variables: [{ name: 'API_KEY', secret: true }] }

it('stages a masked secret and a plain value with the first GitHub deployment', async () => {
  const { posts, client } = open({}, supported)
  await screen.findByText('No variables yet.')
  fireEvent.click(screen.getByRole('button', { name: 'Pick acme/site' }))
  changeField('Unused port', '3000')
  confirm()
  fireEvent.click(deployButton('Add variable'))
  expect(deployButton().disabled).toBe(true)
  expect((screen.getByLabelText('Value') as HTMLInputElement).type).toBe('password')
  changeField('Variable name', 'API_KEY')
  changeField('Value', 'new-secret')
  fireEvent.click(deployButton('Stage variable'))
  expect(document.body.innerHTML).not.toContain('new-secret')
  fireEvent.click(deployButton('Add variable'))
  changeField('Variable name', 'API_KEY')
  fireEvent.click(screen.getByLabelText('Secret'))
  changeField('Value', 'production')
  fireEvent.click(deployButton('Stage variable'))
  expect(screen.getByRole('alert').textContent).toMatch(/already listed/)
  changeField('Variable name', 'MODE')
  fireEvent.click(deployButton('Stage variable'))
  expect(posts).toHaveLength(0)
  fireEvent.click(deployButton())
  await waitFor(() => expect(posts).toHaveLength(1))
  expect(posts[0]).toMatchObject({
    source: { repo: 'https://github.com/acme/site' },
    variables: { version: '', set: [
      { name: 'API_KEY', value: 'new-secret', secret: true },
      { name: 'MODE', value: 'production', secret: false },
    ] },
  })
  expect(client.getMutationCache().getAll()).toHaveLength(0)
  expect(JSON.stringify(client.getQueriesData({}))).not.toContain('new-secret')
})

it('sends only the reviewed version for unchanged workspace variables', async () => {
  const { posts } = open({}, supported, {}, configured)
  await screen.findByText('Secret set')
  fireEvent.click(screen.getByRole('radio', { name: /Workspace/ }))
  changeField('Unused port', '4000')
  confirm()
  fireEvent.click(deployButton())
  await waitFor(() => expect(posts).toHaveLength(1))
  expect(posts[0].variables).toEqual({ version: 'v7' })
})

it('leaves all variables off a running port even after staging an edit', async () => {
  const { posts } = open({}, supported, {}, configured)
  await screen.findByText('Secret set')
  fireEvent.click(deployButton('Remove API_KEY'))
  fireEvent.click(screen.getByRole('radio', { name: /Running port/ }))
  expect(screen.queryByRole('heading', { name: 'Variables' })).toBeNull()
  changeField('HTTP port', '4000')
  confirm()
  fireEvent.click(deployButton())
  await waitFor(() => expect(posts).toHaveLength(1))
  expect(posts[0]).not.toHaveProperty('variables')
})

it('reviews the latest variables at rollback and sends only their version', async () => {
  const old = release({ id: 'old', commit_sha: '1'.repeat(40), port: 3000 })
  const { posts } = open({ history: [old] }, supported, { rollbackId: 'old' }, configured)
  await screen.findByText('Secret set')
  expect(screen.getByText(/latest saved variables/)).toBeTruthy()
  expect(screen.queryByRole('button', { name: 'Add variable' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Replace API_KEY' })).toBeNull()
  confirm()
  fireEvent.click(deployButton('Roll back'))
  await waitFor(() => expect(posts).toEqual([{ public: true, rollback: 'old', port: 3000, variables: { version: 'v7' } }]))
})

it('links Postgres to a first Git deployment without copying a credential into the request or cache', async () => {
  const { posts, client } = open({}, { ...supported, app_services: true })
  fireEvent.click(await screen.findByRole('button', { name: 'Link database' }))
  fireEvent.click(await screen.findByRole('button', { name: 'Link orders' }))
  fireEvent.click(deployButton('Pick acme/site'))
  changeField('Unused port', '4567')
  confirm()
  fireEvent.click(deployButton())
  await waitFor(() => expect(posts).toHaveLength(1))
  expect(posts[0].variables).toEqual({ version: '', set: [{ name: 'DATABASE_URL', service_id: databaseId, secret: true }] })
  expect(JSON.stringify([posts, client.getQueriesData({}), document.body.innerHTML])).not.toContain('must-never-copy')
})

it('requires a ready saved database even when rolling back an older commit', async () => {
  const old = release({ id: 'old', commit_sha: '1'.repeat(40), port: 3000 })
  const { posts } = open({ history: [old] }, { ...supported, app_services: true }, { rollbackId: 'old' },
    { version: 'v3', variables: [{ name: 'DATABASE_URL', secret: true, service_id: 'missing' }] })
  await screen.findByText('DATABASE_URL')
  confirm()
  await waitFor(() => expect(screen.getByRole('alert').textContent).toMatch(/must be ready/))
  expect(screen.queryByRole('button', { name: 'Link database' })).toBeNull()
  expect(deployButton('Roll back').disabled).toBe(true)
  expect(posts).toEqual([])
})

const workerSupport = { ...supported, workers: true, private_repo_deploy: true, app_services: true }
const databaseLink = { name: 'DATABASE_URL', service_id: databaseId, secret: true }

function expectPrivateWorker() {
  expect(screen.queryByRole('radio', { name: /Running port/ })).toBeNull()
  expect(screen.queryByRole('heading', { name: /Endpoint|Scaling/ })).toBeNull()
  expect(screen.queryByLabelText(/port|Health check|Keep running|Anyone with the URL|replica/i)).toBeNull()
}

it('stages a reviewed Postgres reference on the first private Git worker, with no HTTP or scaling fields', async () => {
  const { posts, client } = open({}, workerSupport, { worker: true, databaseId })
  await screen.findByText('orders')
  expectPrivateWorker()
  expect(screen.getByText('Added')).toBeTruthy()
  expect(screen.getByText(/1 change staged/)).toBeTruthy()
  expect((screen.getByLabelText(/^Start command/) as HTMLInputElement).value).toBe('npm start')
  fireEvent.click(deployButton('Pick acme/site'))
  fireEvent.click(deployButton('TypeScript'))
  expect(posts).toEqual([])
  fireEvent.click(deployButton())
  await waitFor(() => expect(posts).toHaveLength(1))
  expect(posts).toEqual([{
    worker: true, public: false, keep_running: true,
    source: { repo: 'https://github.com/acme/site', ref: 'main', installation_id: 42, build: 'npm ci && npm run build', start: 'node dist/worker.js' },
    variables: { version: '', set: [databaseLink] },
  }])
  expect(JSON.stringify([client.getQueriesData({}), posts, document.body.innerHTML])).not.toContain('must-never-copy')
})

it('switches from a running port to a private workspace worker without carrying over web settings', async () => {
  const { posts } = open({}, { enabled: true, workers: true })
  fireEvent.click(await screen.findByRole('radio', { name: /Running port/ }))
  changeField('HTTP port', '4000')
  confirm()
  fireEvent.click(screen.getByRole('radio', { name: /Worker/ }))
  expectPrivateWorker()
  expect(deployButton().disabled).toBe(true)
  fireEvent.click(screen.getByRole('radio', { name: /Workspace/ }))
  fireEvent.click(deployButton('JavaScript'))
  fireEvent.change(screen.getByLabelText(/^Start command/), { target: { value: 'node queue.js' } })
  fireEvent.click(deployButton())
  await waitFor(() => expect(posts).toEqual([{
    worker: true, public: false, keep_running: true, source: { build: 'npm ci', start: 'node queue.js' },
  }]))
})

it.each([{}, { workers: 'true' }, { workers: true, managed_releases: false }])('fails closed for a worker URL without explicit worker support (%j)', async (flags) => {
  const { posts } = open({}, { enabled: true, ...flags }, { worker: true })
  await screen.findByText('Workers are unavailable here')
  expect(screen.queryByRole('button', { name: 'Deploy' })).toBeNull()
  expect(posts).toEqual([])
})

it('keeps an unpublished worker private and prevents a query from changing its type', async () => {
  open({ worker: true }, workerSupport)
  await screen.findByRole('heading', { name: 'New deployment' })
  expectPrivateWorker()
  expect(screen.queryByRole('radio', { name: /Web service/ })).toBeNull()
  cleanup()
  open({ worker: true }, workerSupport, { worker: false })
  await screen.findByText('This sandbox already has a service')
  expect(screen.queryByRole('button', { name: 'Deploy' })).toBeNull()
})

it('redeploys the active worker by id with its pinned source, even if a query requests web', async () => {
  const current = release({ worker: true, state: 'live', start: 'node process.js', commit_sha: 'b'.repeat(40), port: 0 })
  const { posts } = open({ published: true, active_release: current.id, history: [current] }, workerSupport, { fromId: current.id, worker: false })
  await screen.findByText(/the pinned commit bbbbbbb/)
  expectPrivateWorker()
  await screen.findByText('No variables yet.')
  fireEvent.click(deployButton())
  await waitFor(() => expect(posts).toEqual([{ worker: true, public: false, redeploy: 'r' }]))
})

it('rolls a worker back with only the reviewed variable version and no endpoint', async () => {
  const old = release({ worker: true, commit_sha: 'a'.repeat(40), start: 'node jobs.js', port: 0 })
  const { posts } = open({ worker: true, history: [old] }, workerSupport, { rollbackId: old.id }, configured)
  await screen.findByText('Secret set')
  expectPrivateWorker()
  expect(screen.queryByRole('button', { name: 'Add variable' })).toBeNull()
  fireEvent.click(deployButton('Roll back'))
  await waitFor(() => expect(posts).toEqual([{ worker: true, public: false, rollback: 'r', variables: { version: 'v7' } }]))
})

it('requires explicit replacement on the first managed deployment and sends the selected service id after review', async () => {
  const current = release({ state: 'live', kind: 'running_port', repo: undefined, ref: undefined })
  const { posts } = open({ active_release: current.id, published: true, history: [current] }, workerSupport, { databaseId },
    { version: 'v9', variables: [{ name: 'DATABASE_URL', secret: true }] })
  const replace = await screen.findByRole('button', { name: 'Replace DATABASE_URL with orders' })
  expect(screen.queryByRole('radio', { name: /Running port/ })).toBeNull()
  fireEvent.click(screen.getByRole('radio', { name: /Workspace/ }))
  changeField('Unused port', '4000')
  confirm()
  expect(deployButton().disabled).toBe(true)
  fireEvent.click(replace)
  expect(screen.getByText('Updated')).toBeTruthy()
  expect(posts).toEqual([])
  fireEvent.click(deployButton())
  await waitFor(() => expect(posts).toEqual([{
    public: true, port: 4000, health_path: '/', keep_running: true, source: { build: '', start: 'npm start' },
    variables: { version: 'v9', set: [databaseLink] },
  }]))
})

it('keeps the public form and payload when Hosting is off, even with worker and database search parameters', async () => {
  const { posts } = open({}, workerSupport, { worker: true, databaseId }, undefined, false)
  const port = await screen.findByRole('radio', { name: /Running port/ })
  expect(port.tagName).toBe('BUTTON')
  expect(port.getAttribute('aria-checked')).toBe('false')
  expect(screen.queryByText('Service type')).toBeNull()
  expect(screen.queryByText('Fill in npm commands')).toBeNull()
  expect(screen.queryByText('orders')).toBeNull()
  fireEvent.click(port)
  fireEvent.click(screen.getByRole('button', { name: /Node/ }))
  confirm()
  fireEvent.click(deployButton())
  await waitFor(() => expect(posts).toEqual([{ public: true, port: 3030, health_path: '/', keep_running: false }]))
})

it('drops a private worker draft when the rollout switches back to the public form', async () => {
  const { posts, setRedesign } = open({}, workerSupport, {}, undefined, false)
  await screen.findByRole('radio', { name: /Running port/ })
  setRedesign(true)
  fireEvent.click(await screen.findByRole('radio', { name: /Worker/ }))
  fireEvent.change(screen.getByLabelText(/^Start command/), { target: { value: 'node queue.js' } })
  setRedesign(false)
  await screen.findByRole('radio', { name: /Running port/ })
  expect(screen.queryByText('Service type')).toBeNull()
  expect((screen.getByLabelText(/^Start command/) as HTMLInputElement).value).toBe('npm start')
  expect(deployButton().disabled).toBe(true)
  expect(posts).toEqual([])
})
