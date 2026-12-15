// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, expect, it, vi } from 'vitest'
import type { AppStatus, Release } from '@/server/sandbox-app'
import { DeploymentVariables } from './deployment-variables'
import type { AppDatabase, DatabaseCatalog } from '@/server/app-services'

vi.mock('@iconify/react', () => ({ Icon: () => null }))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => '' }))
vi.mock('@tanstack/react-router', async (actual) => ({
  ...await actual<typeof import('@tanstack/react-router')>(),
  Link: ({ children }: { children: string }) => <a>{children}</a>,
}))
const can = vi.fn(() => true)
vi.mock('@/hooks/auth/use-permissions', () => ({ usePermissions: () => ({ can }) }))
vi.mock('../sandbox-context', () => ({
  useActiveInstance: () => ({ instance: { id: 'primary', status: 'running', sessionId: 's1' }, loading: false }),
}))
vi.mock('../ports-tab', () => ({ useDetectedPorts: () => ({ data: [{ port: 3001 }] }) }))

globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  can.mockReturnValue(true)
})

const live: Release = {
  id: 'current', state: 'live', detail: '', kind: 'github', port: 3000, commit_sha: 'a'.repeat(40),
  created_at: '2026-12-12T13:00:00Z', repo: 'https://github.com/example/app',
}
const saved = {
  version: 'version-1',
  variables: [
    // A broken gateway returning a value here must never cause it to be displayed or sent back.
    { name: 'TOKEN', secret: true, value: 'must-never-appear' },
    { name: 'MODE', secret: false, value: 'dev' },
    { name: 'OLD', secret: false, value: 'retire-me' },
  ],
}

function open(options: {
  app?: Partial<AppStatus>
  supported?: boolean
  read?: () => Response | Promise<Response>
  post?: () => Response | Promise<Response>
  catalog?: DatabaseCatalog
  linkDatabase?: string
  detach?: (body: unknown) => Response
} = {}) {
  const requests: string[] = []
  const posts: unknown[] = []
  const app: AppStatus = {
    published: true, keep_running: true, port: live.port, active_release: live.id,
    revision: 1, history: [live], ...options.app,
  }
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    requests.push(url)
    if (url.endsWith('?capabilities=1')) return Response.json({ enabled: true, managed_releases: true, variables: options.supported ?? true, app_services: !!options.catalog })
    if (url.endsWith('/app-services') && options.catalog) {
      if (init?.method === 'POST') {
        const db = { ...JSON.parse(String(init.body)), id: 'new-id', status: 'provisioning', linked_apps: [], credential: 'do-not-copy' }
        options.catalog.services.push(db)
        return Response.json(db)
      }
      return Response.json(options.catalog)
    }
    if (url.endsWith('/app/variables/detach') && options.detach) return options.detach(JSON.parse(String(init?.body)))
    if (url.endsWith('/app/variables')) return options.read ? options.read() : Response.json(saved)
    if (init?.method === 'POST') {
      expect(url).toBe('/v1/sandbox/instances/primary/app')
      posts.push(JSON.parse(String(init.body)))
      return options.post ? options.post() : Response.json({ ...app, pending_release: 'next' })
    }
    return Response.json(app)
  }))
  const onDone = vi.fn()
  const onNew = vi.fn()
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <DeploymentVariables sandboxId="primary" linkDatabase={options.linkDatabase} onDone={onDone} onCancel={() => {}} onNew={onNew} />
    </QueryClientProvider>,
  )
  return { app, requests, posts, onDone, onNew, client }
}

const button = (name: string) => screen.getByRole('button', { name }) as HTMLButtonElement
const change = (label: string | RegExp, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } })
const paste = (text: string) => fireEvent.paste(screen.getByLabelText('Paste .env contents'), { clipboardData: { getData: () => text } })

it('stages replacements, edits and removals, then deploys only the patch against the active release', async () => {
  const { posts, onDone, client, requests } = open()
  await screen.findByText('Secret set')
  expect(screen.getByText(/pinned commit aaaaaaa/)).toBeTruthy()
  expect(screen.getByText(/People and processes with sandbox access/)).toBeTruthy()
  expect(document.body.innerHTML).not.toContain('must-never-appear')
  expect(button('Deploy changes').disabled).toBe(true)
  expect((screen.getByLabelText(/^Unused port/) as HTMLInputElement).value).toBe('3002')

  fireEvent.click(button('Replace TOKEN'))
  const input = screen.getByLabelText('New value') as HTMLInputElement
  expect(input.value).toBe('')
  expect(input.type).toBe('password')
  expect(input.hasAttribute('data-ph-block')).toBe(true)
  fireEvent.click(screen.getByLabelText('Secret'))
  fireEvent.click(button('Stage variable'))
  expect(screen.getByRole('alert').textContent).toMatch(/Enter a new value/)
  fireEvent.click(screen.getByLabelText('Secret'))
  change('New value', 'test-replacement')
  fireEvent.click(button('Stage variable'))
  fireEvent.click(button('Edit MODE'))
  change('Value', 'prod')
  fireEvent.click(button('Stage variable'))
  fireEvent.click(button('Remove OLD'))
  fireEvent.click(button('Undo changes to OLD'))
  expect(screen.getByText('retire-me')).toBeTruthy()
  fireEvent.click(button('Remove OLD'))
  expect(screen.getByText(/3 changes staged/)).toBeTruthy()
  expect(posts).toEqual([])
  for (const port of ['3000', '3001', '8080', '1023', '65536']) {
    change(/^Unused port/, port)
    expect(button('Deploy changes').disabled).toBe(true)
  }
  change(/^Unused port/, '4000')
  fireEvent.click(button('Deploy changes'))
  await waitFor(() => expect(onDone).toHaveBeenCalledWith('next'))
  expect(posts).toEqual([{
    public: true, redeploy: 'current', port: 4000,
    variables: {
      version: 'version-1',
      set: [{ name: 'TOKEN', value: 'test-replacement', secret: true }, { name: 'MODE', value: 'prod', secret: false }],
      remove: ['OLD'],
    },
  }])
  expect(client.getMutationCache().getAll()).toHaveLength(0)
  const retained = JSON.stringify([requests, window.location.href, client.getQueriesData({}), document.body.innerHTML])
  for (const value of ['must-never-appear', 'test-replacement', 'retire-me']) expect(retained).not.toContain(value)
})

it('keeps a pasted block masked, handles atomic validation and lets each staged value be undone', async () => {
  const { posts } = open({ app: { history: [{ ...live, kind: 'workspace', repo: undefined, commit_sha: undefined }] } })
  await screen.findByText('Secret set')
  expect(screen.getByText(/current files in \/workspace/)).toBeTruthy()
  fireEvent.click(button('Paste .env'))
  paste('API=private-content\nPORT=4001')
  expect(screen.getByRole('alert').textContent).toMatch(/reserved/)
  expect(screen.queryByText('API')).toBeNull()
  paste('TOKEN=')
  expect(screen.getByRole('alert').textContent).toMatch(/new value/)
  paste('API=private-content\nMODE=production')
  expect(document.body.innerHTML).not.toContain('private-content')
  expect(screen.getByText(/2 changes staged/)).toBeTruthy()
  fireEvent.click(button('Undo changes to MODE'))
  fireEvent.click(button('Edit API'))
  fireEvent.click(screen.getByLabelText('Secret'))
  expect((screen.getByLabelText('Value') as HTMLTextAreaElement).value).toBe('private-content')
  fireEvent.click(button('Cancel edit'))
  expect(document.body.innerHTML).not.toContain('private-content')
  fireEvent.click(button('Deploy changes'))
  await waitFor(() => expect(posts).toHaveLength(1))
  expect(posts[0]).toMatchObject({ redeploy: 'current', variables: { set: [{ name: 'API', value: 'private-content', secret: true }] } })
})

it('blocks conflicting writes and requires explicit reload without reflecting the response body', async () => {
  const read = vi.fn()
    .mockImplementationOnce(() => Response.json(saved))
    .mockImplementation(() => Response.json({ version: 'v2', variables: [{ name: 'NEW', secret: false, value: 'latest' }] }))
  const { posts, client } = open({ read, post: () => Response.json({ error: 'private rejected payload' }, { status: 409 }) })
  await screen.findByText('Secret set')
  fireEvent.click(button('Remove TOKEN'))
  fireEvent.click(button('Deploy changes'))
  expect((await screen.findByRole('alert')).textContent).toMatch(/Reload and review/)
  expect(document.body.innerHTML).not.toContain('private rejected payload')
  expect(button('Deploy changes').disabled).toBe(true)
  expect(read).toHaveBeenCalledTimes(1)
  expect(client.getMutationCache().getAll()).toHaveLength(0)
  fireEvent.click(button('Discard changes and reload'))
  await screen.findByText('latest')
  expect(screen.queryByRole('alert')).toBeNull()
  expect(button('Deploy changes').disabled).toBe(true)
  fireEvent.click(button('Remove NEW'))
  fireEvent.click(button('Deploy changes'))
  await waitFor(() => expect(posts).toHaveLength(2))
  expect(posts[1]).toMatchObject({ variables: { version: 'v2', remove: ['NEW'] } })
})

it('rejects unsent changes when the live release changes underneath the form', async () => {
  const { client, app, posts } = open()
  await screen.findByText('Secret set')
  fireEvent.click(button('Remove TOKEN'))
  app.active_release = 'other'
  app.history = [{ ...live, id: 'other' }]
  await client.invalidateQueries()
  await screen.findByText(/The active deployment changed/)
  expect(button('Deploy changes').disabled).toBe(true)
  expect(posts).toHaveLength(0)
})

it('shows a safe retry on variable read failure and disables deployment during another release', async () => {
  const read = vi.fn()
    .mockImplementationOnce(() => Response.json({ error: 'untrusted response' }, { status: 503 }))
    .mockImplementation(() => Response.json(saved))
  open({ read, app: { pending_release: 'building' } })
  await screen.findByRole('alert')
  expect(document.body.innerHTML).not.toContain('untrusted response')
  fireEvent.click(button('Try again'))
  await screen.findByText('Secret set')
  fireEvent.click(button('Remove TOKEN'))
  expect(screen.getByText(/A deployment is in progress/)).toBeTruthy()
  expect(button('Deploy changes').disabled).toBe(true)
})

it.each([undefined, { ...live, kind: 'running_port' as const }])('points to a new deployment without an active managed release', async (release) => {
  const { onNew, requests } = open({ app: { history: release ? [release] : [], active_release: release?.id } })
  fireEvent.click(await screen.findByRole('button', { name: 'New deployment' }))
  expect(onNew).toHaveBeenCalledOnce()
  expect(requests.some((url) => url.endsWith('/variables'))).toBe(false)
})

it('never fetches variables for a gateway without the capability', async () => {
  const { requests } = open({ supported: false })
  await screen.findByText('Variables are unavailable here')
  expect(requests.some((url) => url.endsWith('/variables'))).toBe(false)
})

it('never fetches variables for a viewer', async () => {
  can.mockReturnValue(false)
  const { requests } = open()
  await screen.findByText('Your role can’t edit variables')
  expect(requests.some((url) => url.endsWith('/variables'))).toBe(false)
})

it('retains line breaks in pasted secrets and never shows rejected fetch details or duplicates a pending submit', async () => {
  let rejectRequest!: (error: Error) => void
  const pending = new Promise<Response>((_, reject) => { rejectRequest = reject })
  const { posts, client, onDone } = open({ post: () => pending })
  await screen.findByText('Secret set')
  fireEvent.click(button('Add variable'))
  change('Variable name', 'MULTILINE')
  const value = 'private-line-one\nprivate-line-two'
  fireEvent.paste(screen.getByLabelText('Value'), { clipboardData: { getData: () => value } })
  expect(screen.getByText(/Line breaks are preserved/)).toBeTruthy()
  fireEvent.click(button('Stage variable'))
  const form = button('Deploy changes').closest('form')!
  fireEvent.submit(form)
  fireEvent.submit(form)
  expect(button('Deploying').disabled).toBe(true)
  expect(posts).toEqual([{
    public: true, port: 3002, redeploy: 'current',
    variables: { version: 'version-1', set: [{ name: 'MULTILINE', value, secret: true }] },
  }])
  rejectRequest(new Error(value))
  expect((await screen.findByRole('alert')).textContent).toMatch(/Couldn’t confirm/)
  expect(onDone).not.toHaveBeenCalled()
  expect(document.body.innerHTML).not.toContain('private-line')
  expect(client.getMutationCache().getAll()).toHaveLength(0)
  expect(JSON.stringify(client.getQueriesData({}))).not.toContain('private-line')
})

it('keeps submission disabled while loading and fails closed on an incomplete read', async () => {
  let finish!: (response: Response) => void
  const pending = new Promise<Response>((resolve) => { finish = resolve })
  const { posts } = open({ read: () => pending })
  await screen.findByRole('heading', { name: 'Runtime variables' })
  expect(button('Deploy changes').disabled).toBe(true)
  expect(screen.queryByRole('button', { name: 'Add variable' })).toBeNull()
  finish(Response.json({ variables: [{ name: 'PRIVATE', secret: true, value: 'unexpected-body' }] }))
  await screen.findByRole('alert')
  expect(document.body.innerHTML).not.toContain('unexpected-body')
  expect(button('Deploy changes').disabled).toBe(true)
  expect(posts).toHaveLength(0)
})

const postgres: AppDatabase = { id: 'db-1', kind: 'postgres', name: 'orders', linked_apps: [], status: 'ready' }
const linked = { version: 'v2', variables: [{ name: 'DATABASE_URL', secret: true, service_id: postgres.id, value: 'must-never-display' }] }
const databases = (...services: AppDatabase[]): DatabaseCatalog => ({
  services, limit: 2, storage_gib: 2, can_delete: true, can_link: true, can_provision: true,
})

it('opens the requested database for review without staging or deploying a change', async () => {
  const catalog = databases({ ...postgres, id: 'db-2', name: 'other' }, postgres)
  const { posts } = open({ catalog, linkDatabase: postgres.id })
  expect(await screen.findByRole('button', { name: 'Link orders' })).toBe(document.activeElement)
  fireEvent.click(button('Cancel link'))
  expect(button('Deploy changes').disabled).toBe(true)
  expect(posts).toEqual([])
})

it('rechecks database link permission when opened from the map', async () => {
  const { posts } = open({ catalog: { ...databases(postgres), can_link: false }, linkDatabase: postgres.id })
  expect((await screen.findByRole('alert')).textContent).toContain('permission to link')
  expect(screen.queryByRole('button', { name: 'Link orders' })).toBeNull()
  expect(posts).toEqual([])
})

it('creates a Redis database from a deployment, waits for readiness and sends only the typed link', async () => {
  const catalog = databases(postgres)
  const { client, posts } = open({ catalog })
  fireEvent.click(await screen.findByRole('button', { name: 'Link database' }))
  fireEvent.click(await screen.findByRole('button', { name: 'New database' }))
  fireEvent.click(screen.getByRole('radio', { name: 'Redis' }))
  change('Database name', 'sessions')
  fireEvent.click(button('Create and link'))
  await screen.findByText('Provisioning')
  expect(button('Deploy changes').disabled).toBe(true)
  expect(posts).toHaveLength(0)
  expect(catalog.services).toHaveLength(2)
  catalog.services[1].status = 'ready'
  await client.invalidateQueries()
  await waitFor(() => expect(button('Deploy changes').disabled).toBe(false))
  fireEvent.click(button('Deploy changes'))
  await waitFor(() => expect(posts).toHaveLength(1))
  expect(posts[0]).toMatchObject({
    redeploy: 'current', variables: { version: saved.version, set: [{ name: 'REDIS_URL', secret: true, service_id: 'new-id' }] },
  })
  expect(JSON.stringify([posts, client.getQueriesData({}), client.getMutationCache().getAll().map((e) => e.state), document.body.innerHTML])).not.toContain('do-not-copy')
})

it('requires an explicit replacement, protects references from paste and allows undo', async () => {
  const catalog = databases(postgres, { ...postgres, name: 'warehouse', id: 'db-2' })
  const { posts } = open({ catalog, read: () => Response.json(linked) })
  await screen.findByText('orders')
  expect(document.body.innerHTML).not.toContain('must-never-display')
  fireEvent.click(button('Paste .env'))
  paste('OTHER=key\nDATABASE_URL=unintended')
  expect(screen.getByRole('alert').textContent).toContain('replace a database link')
  expect(screen.queryByText('OTHER')).toBeNull()
  fireEvent.click(button('Cancel paste'))
  fireEvent.click(button('Link database'))
  fireEvent.click(button('Replace DATABASE_URL with warehouse'))
  expect(button('Deploy changes').disabled).toBe(false)
  fireEvent.click(button('Undo changes to DATABASE_URL'))
  expect(button('Deploy changes').disabled).toBe(true)
  fireEvent.click(button('Detach DATABASE_URL'))
  fireEvent.click(button('Deploy changes'))
  await waitFor(() => expect(posts).toHaveLength(1))
  expect(posts[0]).toMatchObject({ variables: { version: 'v2', remove: ['DATABASE_URL'] } })
})

it('detaches a saved link from an unpublished deployment without launching it', async () => {
  let attached = true
  const detach = vi.fn(() => {
    attached = false
    return new Response(null, { status: 204 })
  })
  const { posts } = open({
    app: { published: false, active_release: undefined, history: [] },
    read: () => Response.json(attached ? linked : { version: 'v3', variables: [] }),
    catalog: databases(postgres), detach,
  })
  fireEvent.click(await screen.findByRole('button', { name: 'Detach DATABASE_URL' }))
  await screen.findByText('No databases linked.')
  expect(detach).toHaveBeenCalledWith({ version: 'v2', remove: ['DATABASE_URL'] })
  expect(posts).toHaveLength(0)
})

it('withholds database actions and requests when only variables are enabled', async () => {
  const { requests } = open()
  await screen.findByText('Secret set')
  expect(screen.queryByRole('button', { name: 'Link database' })).toBeNull()
  expect(requests.some((url) => url.includes('app-services'))).toBe(false)
})
