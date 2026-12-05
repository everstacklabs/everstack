// @vitest-environment jsdom
import { cleanup, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { SandboxFsEntry } from '@/server/sandbox'

const entries: SandboxFsEntry[] = [
  { name: 'home', is_dir: true, protected: true },
  { name: 'passwd', size: 120, protected: true },
  { name: 'notes.md', size: 57 },
  { name: 'src', is_dir: true },
  { name: '.cache', is_dir: true },
]

vi.mock('@/server/sandbox', () => ({
  listSandboxFs: vi.fn(async () => ({ path: '/', files: entries })),
  readSandboxText: vi.fn(),
  uploadSandboxFile: vi.fn(),
  downloadSandboxFile: vi.fn(),
  mkdirSandboxFs: vi.fn(),
  deleteSandboxFs: vi.fn(),
}))
vi.mock('./sandbox-context', () => ({
  useSandboxContext: () => ({ instances: [{ id: 'sbx', sessionId: 'sess', status: 'running', lifecycleState: 'started' }], activeSandboxId: 'sbx' }),
}))
vi.mock('./lifecycle', () => ({ isSandboxRunning: () => true }))

import { FilesTab } from './files-tab'

afterEach(cleanup)

async function rows() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <FilesTab initialPath="/" onClose={() => {}} />
    </QueryClientProvider>,
  )
  await screen.findByText('notes.md')
  return (name: string) => screen.getByText(name).closest('li') as HTMLElement
}

describe('FilesTab', () => {
  it('offers no delete on rows the server marks as protected', async () => {
    const row = await rows()
    expect(within(row('home')).queryByRole('button', { name: 'Delete' })).toBeNull()
    expect(within(row('passwd')).queryByRole('button', { name: 'Delete' })).toBeNull()
    // A protected file can still be downloaded.
    expect(within(row('passwd')).getByRole('button', { name: 'Download' })).toBeTruthy()
  })

  it('keeps delete on the user\'s own files and folders', async () => {
    const row = await rows()
    expect(within(row('notes.md')).getByRole('button', { name: 'Delete' })).toBeTruthy()
    expect(within(row('src')).getByRole('button', { name: 'Delete' })).toBeTruthy()
  })

  it('keeps hidden files out of the list until asked for', async () => {
    await rows()
    expect(screen.queryByText('.cache')).toBeNull()
    expect(screen.getByText(/1 hidden item/)).toBeTruthy()
  })
})
