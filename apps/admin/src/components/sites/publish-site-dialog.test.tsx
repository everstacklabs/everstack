// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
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
afterEach(() => {
  cleanup()
  submit.mockReset()
})

function choose(site?: Site) {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <PublishSiteDialog site={site} />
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
      <PublishSiteDialog open onOpenChange={close} />
    </QueryClientProvider>,
  )
  expect(
    screen.getByLabelText('Build folder').hasAttribute('webkitdirectory'),
  ).toBe(true)
  expect(screen.getAllByRole('button', { name: 'Publish site' })).toHaveLength(
    1,
  )
  fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' })
  expect(close).toHaveBeenCalledWith(false)
})
