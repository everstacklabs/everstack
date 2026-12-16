// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { ReactNode } from 'react'
import { setActiveOrgId } from '@/lib/active-org'
import { AgentCard, AppAssets, AppCard, AppCover, AppMark } from './app-card'
import type { AppNode } from './map-model'

vi.mock('@tanstack/react-router', () => ({
  Link: ({ children }: { children: ReactNode }) => <a href="/internal">{children}</a>,
}))
const gateway = vi.hoisted(() => ({ base: 'https://gateway.test' }))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => gateway.base }))

const app: AppNode = {
  id: 'example', name: '<img src=x>', status: 'Live', worker: false,
  framework: 'Next.js', host: 'app.example.test',
  databases: [{ id: 'db', name: 'ledger', kind: 'postgres', status: 'ready', linked_apps: ['example'] }],
}

const preview = { releaseId: 'first', ready: true, icon: false }
const http = vi.fn<(url: string, options: RequestInit) => Promise<Response>>()
const create = vi.fn()
const revoke = vi.fn()
const png = () => new Response('pixels', { headers: { 'Content-Type': 'image/png' } })

beforeEach(() => {
  gateway.base = 'https://gateway.test'
  http.mockImplementation(async () => png())
  vi.stubGlobal('fetch', http)
  let count = 0
  create.mockImplementation(() => 'blob:preview-' + ++count)
  vi.stubGlobal('URL', Object.assign(class extends URL {}, { createObjectURL: create, revokeObjectURL: revoke }))
})

afterEach(() => {
  cleanup()
  setActiveOrgId(null)
  vi.unstubAllGlobals()
  vi.clearAllMocks()
})

it('shows a local mark, public address and escaped text without loading customer content', () => {
  const { container } = render(<AppCard app={app} />)
  expect(container.querySelector('[src]')).toBeNull()
  expect(screen.getByText('<img src=x>')).toBeTruthy()
  expect(screen.getByRole('link', { name: /app.example.test/ }).getAttribute('href')).toBe('/internal')
  expect(screen.getByText('Uses ledger')).toBeTruthy()
  expect(container.querySelector('svg title')?.textContent).toBe('Next.js')
})

it('authenticates both PNG requests and preserves the real card until each image decodes', async () => {
  setActiveOrgId('org-active')
  const { container, unmount } = render(<AppCard app={{ ...app, preview: { ...preview, icon: true } }} />)
  const image = await screen.findByAltText('Active release screenshot') as HTMLImageElement
  const icon = await screen.findByAltText('App icon') as HTMLImageElement
  expect(http.mock.calls.map(([url]) => url)).toEqual([
    'https://gateway.test/v1/sandbox/instances/example/app/releases/first/preview',
    'https://gateway.test/v1/sandbox/instances/example/app/releases/first/icon',
  ])
  for (const [, options] of http.mock.calls) {
    expect(options).toMatchObject({
      credentials: 'include', method: 'GET', cache: 'no-store', redirect: 'error', referrerPolicy: 'no-referrer',
      headers: { 'x-org-id': 'org-active' },
    })
  }
  expect(container.querySelector('svg title')?.textContent).toBe('Next.js')
  expect(screen.getByText('HTTP app')).toBeTruthy()
  for (const node of [image, icon]) {
    expect(node.src).toMatch(/^blob:preview-/)
    expect(node.getAttribute('loading')).toBe('lazy')
    expect(node.getAttribute('referrerpolicy')).toBe('no-referrer')
    expect(node.hasAttribute('data-ph-block')).toBe(true)
    expect(node.classList.contains('invisible')).toBe(true)
    fireEvent.load(node)
    expect(node.classList.contains('invisible')).toBe(false)
  }
  expect(image.classList.contains('object-top')).toBe(true)
  expect(image.parentElement?.className).toContain('aspect-[1.7]')
  expect(icon.classList.contains('object-contain')).toBe(true)
  expect(icon.parentElement?.className).toContain('size-6')
  expect(container.querySelector('svg title')).toBeNull()
  expect(screen.queryByText('HTTP app')).toBeNull()
  fireEvent.error(icon)
  expect(screen.queryByAltText('App icon')).toBeNull()
  expect(container.querySelector('svg title')?.textContent).toBe('Next.js')
  expect(revoke).toHaveBeenCalledWith(icon.src)
  unmount()
  expect(revoke).toHaveBeenCalledWith(image.src)
  expect(revoke).toHaveBeenCalledTimes(2)
})

it('removes an old image before the first paint on release, gateway or organization change', async () => {
  const { rerender } = render(<AppCard app={{ ...app, preview }} />)
  const image = await screen.findByAltText('Active release screenshot')
  fireEvent.load(image)
  const next = { ...app, preview: { ...preview, releaseId: 'second' } }
  rerender(<AppCard app={next} />)
  expect(screen.queryByAltText('Active release screenshot')).toBeNull()
  expect(revoke).toHaveBeenCalledWith('blob:preview-1')
  expect((await screen.findByAltText('Active release screenshot')).getAttribute('src')).toBe('blob:preview-2')
  gateway.base = 'https://another.test'
  rerender(<AppCard app={next} />)
  expect(revoke).toHaveBeenCalledWith('blob:preview-2')
  expect(screen.queryByAltText('Active release screenshot')).toBeNull()
  await screen.findByAltText('Active release screenshot')
  expect(http.mock.calls[2][0]).toBe('https://another.test/v1/sandbox/instances/example/app/releases/second/preview')
  setActiveOrgId('another-org')
  rerender(<AppCard app={next} />)
  expect(revoke).toHaveBeenCalledWith('blob:preview-3')
  expect(screen.queryByAltText('Active release screenshot')).toBeNull()
  await screen.findByAltText('Active release screenshot')
  expect(http.mock.calls[3][1].headers).toEqual({ 'x-org-id': 'another-org' })
  rerender(<AppCard app={app} />)
  expect(revoke).toHaveBeenCalledWith('blob:preview-4')
  expect(screen.queryByAltText('Active release screenshot')).toBeNull()
})

it('aborts both requests and drops late responses after unpublish', async () => {
  let finish!: () => void
  const late = new Promise<void>((resolve) => { finish = resolve })
  http.mockImplementation(async () => { await late; return png() })
  const { rerender } = render(<AppCard app={{ ...app, preview: { ...preview, icon: true } }} />)
  rerender(<AppCard app={{ ...app, status: 'Unpublished' }} />)
  expect(http).toHaveBeenCalledTimes(2)
  for (const [, options] of http.mock.calls) expect(options.signal?.aborted).toBe(true)
  await act(async () => finish())
  expect(create).not.toHaveBeenCalled()
  expect(screen.queryByRole('img')).toBeNull()
})

it.each(['https://app.example.test/image', '..', 'a?token=bad', 'a/b'])('never uses arbitrary addresses or paths from %s', (releaseId) => {
  const { container } = render(<AppCard app={{ ...app, framework: '<img>', preview: { ...preview, releaseId } }} />)
  expect(http).not.toHaveBeenCalled()
  expect(container.querySelector('[src]')).toBeNull()
  expect(screen.getByText('HTTP app')).toBeTruthy()
  expect(screen.getByText('app.example.test')).toBeTruthy()
})

it.each(['Stopped', 'Unhealthy', 'Unpublished', 'Failed'])('ignores stale images for a %s release', (status) => {
  const { container } = render(<AppCard app={{ ...app, status, preview }} />)
  expect(http).not.toHaveBeenCalled()
  expect(container.querySelector('img')).toBeNull()
})

it('renders a worker without a URL or simulated output', () => {
  const { container } = render(<AppCard app={{ ...app, worker: true, host: undefined, status: 'Running', preview }} />)
  expect(screen.getByText('Background worker')).toBeTruthy()
  expect(http).not.toHaveBeenCalled()
  expect(container.querySelector('img')).toBeNull()
  expect(container.textContent).not.toContain('example.test')
})

it('keeps the release text and framework mark after an image decode failure', async () => {
  const release = { repo: 'example/app', title: 'Fix <b>layout</b>', ref: 'feature', author: 'Jo', when: new Date().toISOString(), source: 'GitHub', linkable: true }
  const { container } = render(<AppCard app={{ ...app, release, preview }} />)
  const image = await screen.findByAltText('Active release screenshot')
  fireEvent.error(image)
  expect(container.querySelector('img')).toBeNull()
  expect(container.querySelector('svg title')?.textContent).toBe('Next.js')
  expect(screen.getByText('Fix <b>layout</b>')).toBeTruthy()
  expect(screen.getByText('feature')).toBeTruthy()
  expect(screen.getByText('Jo, just now')).toBeTruthy()
  expect(container.querySelector('b')).toBeNull()
  expect(revoke).toHaveBeenCalledWith('blob:preview-1')
  expect(http).toHaveBeenCalledTimes(1)
})

it('leaves the card unchanged on unavailable or non-PNG responses', async () => {
  http.mockResolvedValueOnce(new Response(null, { status: 404 }))
    .mockResolvedValueOnce(new Response('<svg/>', { headers: { 'Content-Type': 'image/svg+xml' } }))
  const { container } = render(<AppCard app={{ ...app, preview: { ...preview, icon: true } }} />)
  await waitFor(() => expect(http).toHaveBeenCalledTimes(2))
  expect(create).not.toHaveBeenCalled()
  expect(container.querySelector('img')).toBeNull()
  expect(screen.getByText('HTTP app')).toBeTruthy()
  expect(container.querySelector('svg title')?.textContent).toBe('Next.js')
})

it('uses a bundled model provider mark with only the agent list fields', () => {
  const { container } = render(<AgentCard agent={{
    id: 'agent', name: 'Guide', model: 'anthropic/claude', description: 'Answers questions', status: 'Live', attention: undefined,
  }} />)
  expect(screen.getByText('Answers questions')).toBeTruthy()
  expect(screen.getByText('anthropic/claude')).toBeTruthy()
  expect(container.querySelector('svg')?.getAttribute('width')).toBe('24')
  expect(container.querySelector('[src]')).toBeNull()
})

it('fetches one icon and one active screenshot for a whole page and drops a revoked URL on tab changes', async () => {
  const node = { ...app, preview: { ...preview, icon: true } }
  const tree = (show: boolean) => (
    <AppAssets app={node} showPreview={show}>
      {Array.from({ length: 20 }, (_, i) => <AppMark key={i} app={node} />)}
      {show && <><AppCover app={node} /><AppCover app={node} /></>}
    </AppAssets>
  )
  const { rerender, unmount } = render(tree(true))
  expect(await screen.findAllByAltText('App icon')).toHaveLength(20)
  const screens = await screen.findAllByAltText('Active release screenshot')
  const src = screens[0].getAttribute('src')
  expect(screens[1].getAttribute('src')).toBe(src)
  expect(http).toHaveBeenCalledTimes(2)
  rerender(tree(false))
  expect(revoke).toHaveBeenCalledWith(src)
  rerender(tree(true))
  expect(screen.queryByAltText('Active release screenshot')).toBeNull()
  expect((await screen.findAllByAltText('Active release screenshot'))[0].getAttribute('src')).not.toBe(src)
  expect(http).toHaveBeenCalledTimes(3)
  unmount()
  expect(revoke).toHaveBeenCalledTimes(3)
})
