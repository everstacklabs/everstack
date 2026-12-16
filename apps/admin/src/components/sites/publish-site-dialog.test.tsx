// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { HostingRedesign } from '@/lib/hosting-redesign'
import { PublishSiteDialog } from './publish-site-dialog'
import type { Site } from '@/server/sites'

const submit = vi.hoisted(() => vi.fn())
vi.mock('@/hooks/auth/use-permissions', () => ({
  usePermissions: () => ({ can: () => true }),
}))
vi.mock('@/server/sites', () => ({
  sitesClient: {},
}))
vi.mock('@/server/site-upload', async (original) => ({
  ...(await original<object>()),
  uploadSite: submit,
}))
beforeEach(() => {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  submit.mockReset()
})

function choose(site?: Site, redesign = false) {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <HostingRedesign value={redesign}><PublishSiteDialog site={site} /></HostingRedesign>
    </QueryClientProvider>,
  )
  fireEvent.click(
    screen.getByRole('button', {
      name: site ? 'Deploy new version' : 'Publish site',
    }),
  )
  const input = screen.getByLabelText('Build folder')
  expect(input.hasAttribute('webkitdirectory')).toBe(true)
  const file = Object.defineProperty(
    new File(['hello'], 'index.html'),
    'webkitRelativePath',
    { value: 'dist/index.html' },
  )
  fireEvent.change(input, { target: { files: [file] } })
}
it('publishes a selected folder and shows the returned live URL', async () => {
  submit.mockResolvedValue({
    url: 'https://one.example',
    slug: 'one',
    version: 1,
  })
  choose()
  fireEvent.change(screen.getByLabelText('Site name'), {
    target: { value: 'one' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Publish site' }))
  expect((await screen.findByRole('link')).getAttribute('href')).toBe(
    'https://one.example',
  )
  expect(submit.mock.calls[0][0][0].path).toBe('index.html')
  expect(submit.mock.calls[0][1]).toEqual({
    slug: 'one',
    spa: false,
    noindex: false,
    createOnly: true,
  })
})
it('preserves settings and allows retry after a failed redeploy', async () => {
  submit.mockRejectedValue(new Error('Upload failed'))
  choose({
    status: 'active',
    slug: 'docs-site',
    access: 'noindex',
    spaFallback: true,
  } as Site)
  expect(
    (screen.getByLabelText('Site name') as HTMLInputElement).readOnly,
  ).toBe(true)
  fireEvent.click(screen.getByRole('button', { name: 'Deploy version' }))
  expect((await screen.findByRole('alert')).textContent).toContain(
    'Upload failed',
  )
  expect(submit.mock.calls[0][1]).toEqual({
    slug: 'docs-site',
    spa: true,
    noindex: true,
    createOnly: false,
  })
  expect(screen.queryByRole('link')).toBeNull()
})

it('opens the build folder picker from the Sites toolbar and forwards dismissal', () => {
  const close = vi.fn()
  render(
    <QueryClientProvider client={new QueryClient()}>
      <PublishSiteDialog open onOpenChange={close} baseDomain="pages.example" />
    </QueryClientProvider>,
  )
  expect(
    screen.getByLabelText('Build folder').hasAttribute('webkitdirectory'),
  ).toBe(true)
  expect(screen.getByText('.pages.example')).toBeTruthy()
  expect(document.activeElement).toBe(screen.getByText('Publish a static site'))
  expect(screen.getAllByRole('button', { name: 'Publish site' })).toHaveLength(
    1,
  )
  fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' })
  expect(close).toHaveBeenCalledWith(false)
})

it('previews the complete hostname without including the routing suffix in the API slug', () => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <PublishSiteDialog open baseDomain="pages.example" hostLabelSuffix="-site" />
    </QueryClientProvider>,
  )
  expect(screen.getByText('-site.pages.example')).toBeTruthy()
  expect((screen.getByLabelText('Site name') as HTMLInputElement).maxLength).toBe(58)
})

it('previews the folder, validates the address and passes the routing and indexing settings', async () => {
  submit.mockResolvedValue({ url: 'https://guide.example', slug: 'guide', version: 1 })
  choose()
  expect(screen.getByText('dist')).toBeTruthy()
  expect(screen.getByText('Review public files')).toBeTruthy()
  fireEvent.change(screen.getByLabelText('Site name'), { target: { value: 'bad-' } })
  expect((screen.getByRole('button', { name: 'Publish site' }) as HTMLButtonElement).disabled).toBe(true)
  fireEvent.change(screen.getByLabelText('Site name'), { target: { value: 'Guide' } })
  fireEvent.click(screen.getByRole('switch', { name: 'Single-page app' }))
  fireEvent.click(screen.getByRole('switch', { name: 'Discourage indexing' }))
  fireEvent.click(screen.getByRole('button', { name: 'Publish site' }))
  await screen.findByRole('link')
  expect(submit.mock.calls[0][1]).toEqual({ slug: 'guide', spa: true, noindex: true, createOnly: true })
})

it('clears the previous folder if a replacement contains private files', () => {
  choose()
  fireEvent.change(screen.getByLabelText('Build folder'), { target: { files: [new File(['hidden'], '.env')] } })
  expect(screen.getByRole('alert').textContent).toContain('private')
  expect(screen.queryByText('dist')).toBeNull()
  expect((screen.getByRole('button', { name: 'Publish site' }) as HTMLButtonElement).disabled).toBe(true)
})

it('aborts a pending upload without losing the selected folder and permits retry', async () => {
  submit.mockImplementationOnce((_, __, ___, signal: AbortSignal) =>
    new Promise((_, reject) => signal.addEventListener('abort', () => reject(new Error('aborted')))))
  choose()
  fireEvent.click(screen.getByRole('button', { name: 'Publish site' }))
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  await waitFor(() => expect(screen.getByRole('alert').textContent).toBe('Upload canceled.'))
  expect(screen.getByText('dist')).toBeTruthy()
  expect((screen.getByRole('button', { name: 'Publish site' }) as HTMLButtonElement).disabled).toBe(false)
})

it.each([false, true])('keeps an unsafe address out of the publish result with Hosting %s', async (redesign) => {
  submit.mockResolvedValue({ url: 'javascript:alert(1)', slug: 'demo', version: 2 })
  choose(undefined, redesign)
  fireEvent.click(screen.getByRole('button', { name: 'Publish site' }))
  expect(await screen.findByText('Site published')).toBeTruthy()
  expect(screen.queryByRole('link')).toBeNull()
  expect(document.body.innerHTML).not.toContain('javascript:')
})

it('keeps the original published site link on a self-hosted instance outside the rollout', async () => {
  submit.mockResolvedValue({ url: 'http://localhost:8089/sites/demo', slug: 'demo', version: 1 })
  choose(undefined, false)
  fireEvent.click(screen.getByRole('button', { name: 'Publish site' }))
  expect((await screen.findByRole('link')).getAttribute('href')).toBe('http://localhost:8089/sites/demo')
})

it.each(['https://person:secret@example.test/', 'https://example.test/?token=private'])('keeps credentials out of self-hosted links (%s)', async (url) => {
  submit.mockResolvedValue({ url, slug: 'demo', version: 1 })
  choose(undefined, false)
  fireEvent.click(screen.getByRole('button', { name: 'Publish site' }))
  await screen.findByText('Site published')
  expect(screen.queryByRole('link')).toBeNull()
  expect(document.body.innerHTML).not.toContain(url)
})
