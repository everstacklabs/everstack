// @vitest-environment jsdom
import { Blob, File } from 'node:buffer'
import { createHash, webcrypto } from 'node:crypto'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { HostingScope } from '@/components/layout/shell/hosting-scope'
import { setActiveOrgId } from '@/lib/active-org'
import { HostingRedesign } from '@/lib/hosting-redesign'
import { bucketTarget } from './hosting-search'
import { ProjectList } from './project-list'
import { ProductionPage } from './project-overview'
import { useProjectCapabilities } from './use-projects'

const session = vi.hoisted(() => ({
  org: 'org', user: 'person', base: 'https://gateway.example.test', navigate: vi.fn(),
}))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => session.base }))
vi.mock('@/hooks/auth/use-auth', () => ({
  useSession: () => ({ data: { user: { organizations: [{ id: session.org }], user: { id: session.user } } } }),
}))
vi.mock('@tanstack/react-router', async (load) => ({
  ...await load<typeof import('@tanstack/react-router')>(),
  useRouterState: ({ select }: { select: (state: unknown) => unknown }) =>
    select({ location: { state: {}, hash: '' }, resolvedLocation: { state: {} } }),
  useNavigate: () => session.navigate,
  Link: ({ children, to, params, search, state: _state, ...rest }: {
    to: string; children: ReactNode; params?: Record<string, string>; search?: unknown; state?: unknown
  }) => <a {...rest} href={to.replace(/\$(\w+)/g, (_, key) => params?.[key] ?? '')}
    data-search={JSON.stringify(search)}>{children}</a>,
}))

const uuid = (i: number) => '12345678-1234-4234-8234-' + String(i).padStart(12, '0')
const project = { name: 'Shop', slug: 'shop', id: uuid(1), production_id: uuid(2), revision: 5 }
const usage = { bytes: 3, objects: 1, reserved_bytes: 0, reserved_objects: 0,
  pending_removal_bytes: 0, pending_removal_objects: 0, observed_at: '2026-12-16T12:34:56Z' }
const empty = { ...usage, bytes: 0, objects: 0 }
const item = { id: uuid(3), kind: 'bucket', placement: 'placed', bucket_id: uuid(4), placement_id: uuid(5),
  name: 'Photos', slug: 'photos', state: 'ready', usage }
const detail = { ...item, component_id: item.id, links: [], limits: {
  file_bytes: 16 * 1024 * 1024, bucket_objects: 5000, instance_bytes: 1073741824, instance_objects: 10000,
} }
const environment = { id: project.production_id, slug: 'production', kind: 'production', project,
  components: [item], links: [], bucket_links: [], truncated: false }
const result = { component_id: uuid(8), bucket_id: uuid(9), placement_id: uuid(10), kind: 'bucket',
  usage: { bytes: 0, objects: 0, reserved_bytes: 0 }, revision: project.revision + 1 }
const service = { project_id: project.id, project_slug: project.slug, slug: item.slug, kind: 'bucket',
  name: item.name, target_id: item.bucket_id, component_id: item.id }
const bytes = new Uint8Array([0, 255, 7])
const file = { id: uuid(6), key: '写真/oat.jpg', size_bytes: 3, changed_at: usage.observed_at,
  sha256: createHash('sha256').update(bytes).digest('hex') }
const caps = { hosting_redesign: true, enabled: true, can_write: true, can_place: true, can_change_production: true,
  can_delete: true, buckets: true, can_write_buckets: true, can_delete_bucket_files: true, can_delete_buckets: true }
const projects = '/v1/hosting/projects'
const production = projects + '/shop/environments/production'
const expanded = production + '?include=products'
const collection = projects + '/' + project.id + '/environments/' + project.production_id + '/buckets'
const bucket = collection + '/' + item.bucket_id
const files = bucket + '/files'
const firstPage = files + '?limit=50'
const object = files + '/' + file.id
const directory = projects + '?view=services&include=products'
const capabilities = '/v1/hosting/capabilities'
const json = (data: unknown, status = 200) => Response.json(data, { status })
const binary = () => new Response(bytes, { headers: { 'Content-Type': 'application/octet-stream' } })

function Home() {
  const { data } = useProjectCapabilities()
  return data ? <ProjectList caps={data} page={0} onPage={() => {}} /> : null
}

function setup(page: 'home' | 'map' | 'files' | 'settings' = 'files', options: {
  redesign?: boolean; selected?: string
  route?: (path: string, init: RequestInit) => Response | Promise<Response> | undefined
} = {}) {
  const calls: Array<{ path: string; init: RequestInit }> = []
  vi.stubGlobal('fetch', async (url: string, init: RequestInit) => {
    const { pathname, search } = new URL(url, session.base)
    const path = pathname + search
    calls.push({ path, init })
    const response = options.route?.(path, init)
    if (response) return response
    if (path === '/api/access/me') return json({ enforced: true, permissions: ['sandboxes.view', 'sandboxes.read'] })
    if (path.endsWith('ListSandboxInstances')) return json({ instances: [] })
    if (init.method && init.method !== 'GET') throw new Error('Unexpected write')
    if (path === capabilities) return json(caps)
    if (path === projects) return json({ projects: [project] })
    if (path === '/v1/hosting/unplaced') return json({ resources: [], suggestions: [] })
    if (path === expanded) return json(environment)
    if (path === production) return json({ ...environment, components: [], bucket_links: undefined })
    if (path === directory) return json({ services: [service] })
    if (path === bucket) return json(detail)
    if (path === firstPage) return json({ files: [file] })
    return json({}, 404)
  })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const tree = (selected = options.selected ?? item.id, current = page) =>
    <QueryClientProvider client={client}><HostingRedesign value={options.redesign ?? true}><HostingScope>
      {current === 'home' ? <Home /> :
        <ProductionPage slug={project.slug} search={current === 'map' ? {} : { service: selected, tab: current }} />}
    </HostingScope></HostingRedesign></QueryClientProvider>
  const view = render(tree())
  return {
    calls, client, rerender: (selected?: string, current?: typeof page) => view.rerender(tree(selected, current)),
    requests: (path: string) => calls.filter((call) => call.path === path).map((call) => call.init),
    reload: (prefix: string) => act(async () => { await client.invalidateQueries({ queryKey: [prefix] }) }),
  }
}

const button = (name: string | RegExp) => screen.getByRole<HTMLButtonElement>('button', { name })
const click = (name: string | RegExp) => fireEvent.click(button(name))
const fill = (label: string | RegExp, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } })
const change = (...files: File[]) => fireEvent.change(screen.getByLabelText('Select files to upload'), { target: { files } })
const list = () => screen.findByRole('table', { name: 'Files' })
const inDialog = () => within(screen.getByRole('dialog'))
const choice = /^File storage A bucket/
const start = async (home = false) => {
  fireEvent.click(await screen.findByRole('button', { name: home ? 'New project' : 'Add' }))
  click(choice)
  if (home) fill('Project name', project.name)
  fill('Bucket name', ' Photos ')
}

beforeEach(() => {
  session.org = 'org'
  session.user = 'person'
  setActiveOrgId(session.org)
  // jsdom's emulated Blob lacks arrayBuffer. Use real binary Web API bodies.
  vi.stubGlobal('Blob', Blob)
  vi.stubGlobal('crypto', webcrypto)
  vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
})
afterEach(() => {
  cleanup()
  setActiveOrgId(null)
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  session.navigate.mockReset()
})

it('loads cards from the expanded Production read, keeps the project list plain and resolves directory component IDs', async () => {
  const { calls, requests } = setup('home', { route(path) {
    if (path === directory) return json({ services: [{ ...service, project_slug: 'old', name: 'Photos stale' }, service] })
  } })
  const open = await screen.findByRole('link', { name: 'Open Photos' })
  expect(open.getAttribute('data-search')).toBe(JSON.stringify({ service: item.id }))
  expect(requests(projects)).toHaveLength(1)
  expect(requests(expanded)).toHaveLength(1)
  click('List')
  expect(screen.getByText('Photos')).toBeTruthy()
  click('New project')
  fireEvent.change(inDialog().getByRole('textbox'), { target: { value: 'Photos' } })
  click(/^Search across Hosting/)
  fireEvent.click(await screen.findByRole('button', { name: /Photos Shop · File storage/ }))
  expect(requests(directory)).toHaveLength(1)
  expect(calls.some(({ path }) => path.includes('Photos'))).toBe(false)
  expect(session.navigate).toHaveBeenCalledWith(bucketTarget('shop', item.id))
})

it('links to the bucket from the project map and local palette without connecting an app or consulting the directory', async () => {
  const { requests } = setup('map')
  const link = await screen.findByRole('link', { name: /Photos/ })
  expect(link.getAttribute('data-search')).toBe(JSON.stringify({ service: item.id }))
  expect(link.textContent).toContain('1 file · 3 B')
  click('Add')
  fireEvent.change(inDialog().getByRole('textbox'), { target: { value: 'photos' } })
  click(/Photos File storage Go to/)
  expect(session.navigate).toHaveBeenCalledWith(bucketTarget('shop', item.id))
  expect(requests(directory)).toHaveLength(0)
})

it.each([false, undefined, 'true', 1])('keeps File storage inactive with buckets=%s', async (buckets) => {
  const { calls, requests } = setup('files', { route: (path) => path === capabilities ? json({ ...caps, buckets }) : undefined })
  await screen.findByRole('dialog')
  expect(button(choice).disabled).toBe(true)
  expect(requests(production)).toHaveLength(1)
  expect(calls.some(({ path }) => path.includes('include=products') || path.startsWith(collection))).toBe(false)
})

it('does not fetch products outside the confirmed console rollout', async () => {
  const { requests } = setup('files', { redesign: false })
  await screen.findByRole('dialog')
  expect(requests(expanded)).toHaveLength(0)
  expect(requests(bucket)).toHaveLength(0)
})

it('requires a matching component in this Production before reading files', async () => {
  const { requests } = setup('files', { selected: item.bucket_id })
  await screen.findByText('Service not found in Production')
  expect(requests(bucket)).toHaveLength(0)
})

it('creates the home project once, locks the request after a timeout and returns to the new placement on replay', async () => {
  let attempt = 0
  const { requests } = setup('home', { route(path, init) {
    if (path === projects && init.method === 'POST') return json(project, 201)
    if (path === collection) return ++attempt === 1 ? Promise.reject(new TypeError('timeout')) : json(result, 201)
  } })
  await start(true)
  click('Create bucket')
  await screen.findByText('Retry same request')
  expect(screen.getByLabelText('Bucket name').matches(':disabled')).toBe(true)
  expect(screen.getByText('Project created · Shop')).toBeTruthy()
  click('Retry same request')
  await waitFor(() => expect(session.navigate).toHaveBeenCalledWith(expect.objectContaining({
    params: { project: 'shop' }, state: { hostingReturn: expect.objectContaining({ resource: 'bucket/' + result.component_id }) },
  })))
  expect(requests(projects).filter(({ method }) => method === 'POST')).toHaveLength(1)
  const bodies = requests(collection).map((init) => JSON.parse(String(init.body)))
  expect(bodies).toEqual([expect.objectContaining({ name: 'Photos', slug: 'photos', revision: project.revision,
    request_id: expect.stringMatching(/^[a-f0-9-]{36}$/) }), bodies[0]])
})

it('does not replay an uncertain project POST', async () => {
  const { requests } = setup('home', { route(path, init) {
    if (path === projects && init.method === 'POST') return Promise.reject(new TypeError('timeout'))
  } })
  await start(true)
  click('Create bucket')
  await screen.findByText('Check Projects')
  click('Check Projects')
  expect(requests(projects).filter(({ method }) => method === 'POST')).toHaveLength(1)
  expect(requests(collection)).toHaveLength(0)
})

it('requires a fresh review after a revision conflict, then allocates a distinct slug and request', async () => {
  let revision = project.revision
  const { requests } = setup('map', { route(path) {
    if (path === expanded) return json({ ...environment, project: { ...project, revision } })
    if (path === collection) {
      if (revision === project.revision) {
        revision++
        return json({ code: 'changed' }, 409)
      }
      return json({ ...result, revision: revision + 1 }, 201)
    }
  } })
  await start()
  click('Create bucket')
  await screen.findByText('Reload project')
  const before = requests(expanded).length
  click('Reload project')
  await screen.findByText(/Project refreshed/)
  expect(requests(expanded)).toHaveLength(before + 1)
  click('Create bucket')
  await waitFor(() => expect(session.navigate).toHaveBeenCalledOnce())
  const [first, second] = requests(collection).map((init) => JSON.parse(String(init.body)))
  expect(first).toMatchObject({ revision: 5, slug: 'photos-2' })
  expect(second).toMatchObject({ revision: 6, slug: 'photos-2' })
  expect(first.request_id).not.toBe(second.request_id)
})

it('uses a header for exact name filters, shows partial paging errors and clears the filter', async () => {
  const next = firstPage + '&after=' + file.id
  const { calls, requests, client } = setup('files', { route(path, init) {
    if (path === firstPage) return new Headers(init.headers).has('X-Bucket-Key') ? json({ files: [] }) :
      json({ files: [file], next: file.id })
    if (path === next) return json({ error: 'private backend error' }, 503)
  } })
  await list()
  click('Load more')
  await screen.findByText(/Only some files are shown/)
  expect(screen.getByText(file.key)).toBeTruthy()
  expect(screen.queryByText(/private backend/)).toBeNull()
  fill('Exact file name', '../bad')
  expect(button('Filter').disabled).toBe(true)
  fill('Exact file name', 'folder/夏.jpg')
  click('Filter')
  await screen.findByText('No file with this name.')
  expect(new Headers(requests(firstPage).at(-1)!.headers).get('X-Bucket-Key')).toBe(Buffer.from('folder/夏.jpg').toString('base64url'))
  expect(calls.some(({ path }) => path.includes('folder'))).toBe(false)
  expect(client.getQueryCache().getAll().some((entry) => entry.queryHash.includes('folder'))).toBe(false)
  click('Clear filter')
  await list()
  expect(new Headers(requests(firstPage).at(-1)!.headers).has('X-Bucket-Key')).toBe(false)
})

it('sends the immutable File after hashing, preserves the receipt on 202 and never stores uploads in Query data', async () => {
  const body = new File([bytes], 'oat.jpg')
  let attempt = 0
  const { requests, client } = setup('files', { route(path) {
    if (path === files) return ++attempt === 1 ? json({ id: file.id, state: 'verifying' }, 202) : json(file)
  } })
  await list()
  change(body)
  fill('File name 1', file.key)
  click('Upload 1 file')
  await screen.findByText(/Verification pending/)
  expect(screen.queryByText('1 file uploaded.')).toBeNull()
  expect(screen.getByLabelText<HTMLInputElement>('File name 1').readOnly).toBe(true)
  click('Retry same upload')
  await screen.findByText('1 file uploaded.')
  const [first, replay] = requests(files)
  expect(first.body).toBe(body)
  expect(replay.body).toBe(body)
  expect(first.headers).toEqual(replay.headers)
  expect(new Headers(first.headers).get('X-Content-SHA256')).toBe(file.sha256)
  expect(client.getMutationCache().getAll()).toHaveLength(0)
  expect(requests(bucket).length).toBeGreaterThan(1)
  expect(requests(expanded).length).toBeGreaterThan(1)
})

it('rejects oversize and duplicate drafts and keeps only the failed file after a partial upload', async () => {
  const { requests } = setup('files', { route(path) {
    if (path === bucket) return json({ ...detail, limits: { ...detail.limits, file_bytes: 3 } })
    if (path === files) return requests(files).length === 1 ? json(file, 201) : json({ code: 'conflict' }, 409)
  } })
  await list()
  change(new File(['too large'], 'large.txt'))
  expect(button('Upload 1 file').disabled).toBe(true)
  click('Remove large.txt from uploads')
  change(new File([bytes], 'oat.jpg'), new File([bytes], 'oat.jpg'))
  expect(button('Upload 2 files').disabled).toBe(true)
  fill('File name 1', file.key)
  click('Upload 2 files')
  await screen.findByText('1 file uploaded.')
  expect(screen.getByText(/Nothing was overwritten/)).toBeTruthy()
  expect(screen.getByLabelText<HTMLInputElement>('File name 1').value).toBe('oat.jpg')
  expect(screen.queryByLabelText('File name 2')).toBeNull()
})

it('stops a batch after a quota error and lets the user retry the remaining files', async () => {
  const { requests } = setup('files', { route: (path) => path === files ? json({ code: 'quota' }, 409) : undefined })
  await list()
  change(new File([bytes], 'oat.jpg'), new File([bytes], 'another.jpg'))
  click('Upload 2 files')
  await screen.findByText(/Storage limit reached/)
  expect(requests(files)).toHaveLength(1)
  expect(screen.getByLabelText('File name 2')).toBeTruthy()
})

it('explains a used upload request and retries it under a new request id', async () => {
  const { requests } = setup('files', { route(path) {
    if (path === files) return requests(files).length === 1 ? json({ code: 'request_used' }, 409) : json(file, 201)
  } })
  await list()
  change(new File([bytes], 'oat.jpg'))
  fill('File name 1', file.key)
  click('Upload 1 file')
  await screen.findByText('This upload request was already used. Check the file list, then upload again.')
  expect(screen.queryByText(/creating another bucket/)).toBeNull()
  expect(screen.getByLabelText<HTMLInputElement>('File name 1').readOnly).toBe(false)
  click('Upload 1 file')
  await screen.findByText('1 file uploaded.')
  const [first, retry] = requests(files)
  expect(new Headers(retry.headers).get('Idempotency-Key')).not.toBe(new Headers(first.headers).get('Idempotency-Key'))
  expect(retry.body).toBe(first.body)
})

it('downloads verified bytes through a temporary local URL with only the final name', async () => {
  const create = vi.fn(() => 'blob:local')
  const revoke = vi.fn()
  vi.stubGlobal('URL', class extends URL { static createObjectURL = create; static revokeObjectURL = revoke })
  const save = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
  const { requests } = setup('files', { route: (path) => path === object ? binary() : undefined })
  await list()
  click('Download ' + file.key)
  await waitFor(() => expect(save).toHaveBeenCalledOnce())
  expect(save.mock.instances[0]).toMatchObject({ download: 'oat.jpg', href: 'blob:local' })
  expect(requests(object)[0]).toMatchObject({ method: 'GET', credentials: 'include' })
  expect(create).toHaveBeenCalledWith(expect.objectContaining({ size: 3 }))
  await waitFor(() => expect(revoke).toHaveBeenCalledWith('blob:local'), { timeout: 1800 })
})

it('dismisses a confirmation when a different file appears under the same name', async () => {
  let id = file.id
  const { requests, reload } = setup('files', { route: (path) => path === firstPage ? json({ files: [{ ...file, id }] }) : undefined })
  await list()
  click('Delete ' + file.key)
  expect(inDialog().getByText(file.key)).toBeTruthy()
  id = uuid(100)
  await reload('hosting-bucket')
  await screen.findByText(/The file list changed/)
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(requests(object)).toHaveLength(0)
  expect(requests(files + '/' + id)).toHaveLength(0)
})

it('confirms file removal once and retries pending cleanup by immutable ID even if the name is reused', async () => {
  let deleting = false
  const { requests } = setup('files', { route(path, init) {
    if (path === firstPage && deleting) return json({ files: [{ ...file, id: uuid(100) }] })
    if (path === object && init.method === 'DELETE') {
      if (deleting) return new Response(null, { status: 204 })
      deleting = true
      return json({ id: file.id, state: 'deleting' }, 202)
    }
  } })
  await list()
  click('Delete ' + file.key)
  expect(requests(object)).toHaveLength(0)
  click('Delete file')
  await screen.findByText('Retry deletion')
  expect(screen.queryByText('File deleted.')).toBeNull()
  click('Retry deletion of ' + file.key)
  await screen.findByText('File deleted.')
  expect(requests(object).map(({ body }) => JSON.parse(String(body)))).toEqual([{ confirm: file.id }, { confirm: file.id }])
  expect(requests(files + '/' + uuid(100))).toHaveLength(0)
})


it('shows disabled controls and an owner lock to members', async () => {
  setup('files', { route: (path) => path === capabilities ? json({ ...caps, can_change_production: false }) : undefined })
  await list()
  expect(screen.getByRole('note').textContent).toContain('Only owners and admins')
  expect(button('Upload').disabled).toBe(true)
  expect(screen.queryByLabelText('Select files to upload')).toBeNull()
  expect(button('Delete ' + file.key).disabled).toBe(true)
  expect(button('Download ' + file.key).disabled).toBe(false)
})

it('does not offer write controls to readers without the independent file permissions', async () => {
  setup('files', { route: (path) => path === capabilities ?
    json({ ...caps, can_write_buckets: 'true', can_delete_bucket_files: 1 }) : undefined })
  await list()
  expect(screen.queryByRole('button', { name: 'Upload' })).toBeNull()
  expect(screen.queryByLabelText('Select files to upload')).toBeNull()
  expect(screen.queryByRole('button', { name: 'Delete ' + file.key })).toBeNull()
  expect(button('Download ' + file.key).disabled).toBe(false)
})

it('drops a selected file and queued bytes when a capability refresh fails', async () => {
  let allowed = true
  const { reload, requests } = setup('files', { route(path) {
    if (!allowed && path === capabilities) return new Response(null, { status: 503 })
  } })
  await list()
  change(new File([bytes], 'draft.jpg'))
  click('Delete ' + file.key)
  expect(inDialog().getByText(file.key)).toBeTruthy()
  allowed = false
  await reload('hosting-capabilities')
  await waitFor(() => expect(screen.queryByText(file.key)).toBeNull())
  expect(screen.queryByLabelText('File name 1')).toBeNull()
  expect(requests(object)).toHaveLength(0)
  allowed = true
  await reload('hosting-capabilities')
  await list()
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(screen.queryByLabelText('File name 1')).toBeNull()
})

it('aborts a pending batch on an organization switch before sending the next body', async () => {
  let resolve!: (value: Response) => void
  const pending = new Promise<Response>((finish) => { resolve = finish })
  const { requests } = setup('files', { route: (path) => path === files ? pending : undefined })
  await list()
  change(new File([bytes], 'oat.jpg'), new File([bytes], 'other.jpg'))
  fill('File name 1', file.key)
  click('Upload 2 files')
  await screen.findByText('Uploading 1 of 2…')
  act(() => setActiveOrgId('another'))
  expect(requests(files)[0].signal?.aborted).toBe(true)
  await act(async () => { resolve(json(file, 201)); await pending })
  expect(requests(files)).toHaveLength(1)
  expect(screen.queryByText(file.key)).toBeNull()
})

it('cancels a download on selection change and never opens a local URL for the stale file', async () => {
  let resolve!: (value: Response) => void
  const pending = new Promise<Response>((finish) => { resolve = finish })
  const create = vi.fn()
  vi.stubGlobal('URL', class extends URL { static createObjectURL = create })
  const { rerender, requests } = setup('files', { route: (path) => path === object ? pending : undefined })
  await list()
  click('Download ' + file.key)
  await screen.findByText('Downloading file…')
  rerender(uuid(100))
  await screen.findByText('Service not found in Production')
  expect(requests(object)[0].signal?.aborted).toBe(true)
  await act(async () => { resolve(binary()); await pending })
  expect(create).not.toHaveBeenCalled()
})

it.each([401, 403])('removes files when the server revokes download access with HTTP %i', async (status) => {
  const { requests } = setup('files', { route: (path) =>
    path === object ? new Response('sensitive upstream failure', { status }) : undefined })
  await list()
  click('Download ' + file.key)
  await screen.findByText('Your access to file storage changed')
  expect(screen.queryByText(file.key)).toBeNull()
  expect(document.body.textContent).not.toContain('sensitive')
  expect(requests(capabilities)).toHaveLength(2)
  expect(requests(firstPage)).toHaveLength(1)
  expect(requests(expanded)).toHaveLength(1)
})

it('does not send the next file after upload authorization is revoked', async () => {
  const { requests } = setup('files', { route: (path) => path === files ? json({}, 403) : undefined })
  await list()
  change(new File([bytes], 'a.jpg'), new File([bytes], 'b.jpg'))
  click('Upload 2 files')
  await screen.findByText('Your access to file storage changed')
  expect(requests(files)).toHaveLength(1)
  expect(screen.queryByLabelText('File name 1')).toBeNull()
})

it.each([
  [usage, 'Delete 1 file in Files first.'],
  [{ ...empty, reserved_objects: 1 }, 'Wait for uploads to finish.'],
  [{ ...empty, pending_removal_objects: 1 }, 'Wait for files to finish deleting.'],
] as const)('blocks removal while files or cleanup remain (%j)', async (current, reason) => {
  const { requests } = setup('settings', { route: (path) => path === bucket ? json({ ...detail, usage: current }) : undefined })
  await screen.findByText(reason)
  expect(button('Delete bucket').disabled).toBe(true)
  expect(button('Connect an app, Coming soon').disabled).toBe(true)
  expect(button('Public links, Coming soon').disabled).toBe(true)
  expect(requests(firstPage)).toHaveLength(0)
  fill('Filter settings', 'private')
  expect(screen.queryByRole('button', { name: 'Delete bucket' })).toBeNull()
})

it('requires the exact bucket name and a fresh review to finish a pending delete', async () => {
  let closing = false
  const { requests } = setup('settings', { route(path, init) {
    if (path !== bucket) return
    if (init.method === 'GET') return json({ ...detail, usage: empty, state: closing ? 'closing' : 'ready' })
    if (closing) return json({ ...project, revision: project.revision + 1 })
    closing = true
    return json({ state: 'closing' }, 202)
  } })
  fireEvent.click(await screen.findByRole('button', { name: 'Delete bucket' }))
  const label = /Type Photos to delete/
  fill(label, 'Photos ')
  expect(inDialog().getByRole<HTMLButtonElement>('button', { name: 'Delete bucket' }).disabled).toBe(true)
  fill(label, 'Photos')
  fireEvent.click(inDialog().getByRole('button', { name: 'Delete bucket' }))
  await screen.findByText('Finish deletion')
  expect(session.navigate).not.toHaveBeenCalled()
  click('Finish deletion')
  expect(screen.getByLabelText<HTMLInputElement>(label).value).toBe('')
  fill(label, 'Photos')
  fireEvent.click(inDialog().getByRole('button', { name: 'Finish deletion' }))
  await waitFor(() => expect(session.navigate).toHaveBeenCalledWith({
    to: '/hosting/$project/production', params: { project: project.slug }, replace: true,
  }))
  const bodies = requests(bucket).filter(({ method }) => method === 'DELETE').map(({ body }) => JSON.parse(String(body)))
  expect(bodies).toEqual([{ revision: 5, confirm: 'Photos' }, { revision: 5, confirm: 'Photos' }])
})

it('invalidates a bucket confirmation when the project revision changes', async () => {
  let revision = project.revision
  const { requests, reload } = setup('settings', { route(path) {
    if (path === bucket) return json({ ...detail, usage: empty })
    if (path === expanded) return json({ ...environment, project: { ...project, revision } })
  } })
  fireEvent.click(await screen.findByRole('button', { name: 'Delete bucket' }))
  fill(/Type Photos to delete/, 'Photos')
  revision++
  await reload('hosting-production')
  await screen.findByText(/Close and review/)
  expect(inDialog().getByRole<HTMLButtonElement>('button', { name: 'Delete bucket' }).disabled).toBe(true)
  expect(requests(bucket).some(({ method }) => method === 'DELETE')).toBe(false)
})


it('keeps a 202 closing bucket fenced while switching between Settings and Files', async () => {
  const { rerender, requests } = setup('settings', { route(path, init) {
    if (path === bucket) return init.method === 'DELETE' ? json({ state: 'closing' }, 202) : json({ ...detail, usage: empty })
    if (path === firstPage) return json({ files: [] })
  } })
  fireEvent.click(await screen.findByRole('button', { name: 'Delete bucket' }))
  fill(/Type Photos to delete/, 'Photos')
  fireEvent.click(inDialog().getByRole('button', { name: 'Delete bucket' }))
  await screen.findByText('Finish deletion')
  rerender(item.id, 'files')
  await screen.findByText('No files yet.')
  expect(button('Upload').disabled).toBe(true)
  expect(screen.getByLabelText('Select files to upload').matches(':disabled')).toBe(true)
  expect(requests(files)).toHaveLength(0)
})

it('keeps pending deletions separate and forgets only the missing original after cleanup', async () => {
  const other = { ...file, id: uuid(7), key: 'other.jpg' }
  let deleted = false
  setup('files', { route(path, init) {
    if (path === firstPage) return json({ files: deleted ? [other] : [file, other] })
    if (init.method !== 'DELETE') return
    if (path === object && deleted) return json({}, 404)
    if (path === object) deleted = true
    return json({ id: JSON.parse(String(init.body)).confirm, state: 'deleting' }, 202)
  } })
  await list()
  for (const entry of [file, other]) {
    click('Delete ' + entry.key)
    click('Delete file')
    await screen.findByRole('button', { name: 'Retry deletion of ' + entry.key })
  }
  click('Retry deletion of ' + file.key)
  await screen.findByText(/The original file is no longer available/)
  expect(screen.queryByRole('button', { name: 'Retry deletion of ' + file.key })).toBeNull()
  expect(button('Retry deletion of ' + other.key).disabled).toBe(false)
})

it('removes both the cached file list and editable drafts on loss of list access', async () => {
  let denied = false
  const { requests } = setup('files', { route: (path) =>
    path === firstPage && denied ? new Response(null, { status: 403 }) : undefined })
  await list()
  change(new File([bytes], 'draft.jpg'))
  denied = true
  click('Refresh files')
  await screen.findByText('Your access to file storage changed')
  expect(screen.queryByText(file.key)).toBeNull()
  expect(screen.queryByLabelText('File name 1')).toBeNull()
  expect(requests(firstPage)).toHaveLength(2)
})

it('rechecks a new role without carrying over a file, draft or confirmation from the old role', async () => {
  let production = true
  const { requests, reload } = setup('files', { route(path) {
    if (path === capabilities) return json({ ...caps, can_change_production: production })
    if (path === firstPage && !production) return json({ files: [] })
  } })
  await list()
  change(new File([bytes], 'draft.jpg'))
  click('Delete ' + file.key)
  production = false
  await reload('hosting-capabilities')
  await screen.findByText('No files yet.')
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(screen.queryByText(file.key)).toBeNull()
  expect(screen.queryByLabelText('File name 1')).toBeNull()
  expect(button('Upload').disabled).toBe(true)
  expect(requests(expanded)).toHaveLength(2)
  expect(requests(object)).toHaveLength(0)
})

it('makes no bucket requests without a signed-in caller even when capabilities are cached', async () => {
  session.user = ''
  const { requests } = setup()
  await screen.findByRole('dialog')
  expect(button(choice).disabled).toBe(true)
  expect(requests(expanded)).toHaveLength(0)
  expect(requests(bucket)).toHaveLength(0)
})

it('offers no destructive action on inconsistent pages until the user refreshes', async () => {
  const { requests } = setup('files', { route(path) {
    if (path === firstPage) return json({ files: [file], next: file.id })
    if (path.startsWith(firstPage + '&after=')) return json({ files: [{ ...file, id: uuid(101) }] })
  } })
  await list()
  click('Load more')
  await screen.findByText('The file list changed. Refresh it before continuing.')
  expect(screen.queryByRole('button', { name: 'Delete ' + file.key })).toBeNull()
  click('Refresh files')
  await list()
  expect(button('Delete ' + file.key).disabled).toBe(false)
  expect(requests(firstPage)).toHaveLength(2)
})

it('offers no generic detach for a bucket and blocks project deletion until storage is removed', async () => {
  const { calls } = setup('map')
  fireEvent.keyDown(await screen.findByRole('button', { name: 'Project settings' }), { key: 'Enter' })
  const menu = within(await screen.findByRole('menu'))
  expect(menu.queryByText('Remove resource')).toBeNull()
  fireEvent.click(menu.getByText('Delete project'))
  await screen.findByText(/Delete file storage in its Settings/)
  fill(/Type Shop to delete/, 'Shop')
  expect(button('Delete project').disabled).toBe(true)
  expect(calls.some(({ init }) => init.method === 'DELETE')).toBe(false)
})

it('keeps a deleted creation receipt terminal and never asks for another creation', async () => {
  const { requests } = setup('map', { route: (path) => path === collection ? json({ code: 'request_used' }, 409) : undefined })
  await start()
  click('Create bucket')
  await screen.findByText('Check project')
  expect(screen.queryByText('Retry same request')).toBeNull()
  click('Check project')
  expect(requests(collection)).toHaveLength(1)
  expect(session.navigate).toHaveBeenCalledWith({ to: '/hosting/$project/production', params: { project: 'shop' } })
})


it('refreshes the active map before closing the create form aborts its controller', async () => {
  let created = false
  const order: string[] = []
  session.navigate.mockImplementationOnce(() => { order.push('navigate') })
  setup('map', { route(path) {
    if (path === collection) { created = true; return json(result, 201) }
    if (path === expanded && created) {
      order.push('read')
      return json({ ...environment, project: { ...project, revision: result.revision }, components: [item, {
        ...item, id: result.component_id, bucket_id: result.bucket_id, placement_id: result.placement_id,
        name: 'Artwork', slug: 'artwork', usage: empty,
      }] })
    }
  } })
  await start()
  fill('Bucket name', 'Artwork')
  click('Create bucket')
  await screen.findByRole('link', { name: /Artwork/ })
  expect(order).toEqual(['read', 'navigate'])
})
