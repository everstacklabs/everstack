// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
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

// Keep asynchronous icon downloads from outliving the jsdom document.
vi.mock('@iconify/react', () => ({ Icon: () => null }))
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
vi.mock('@tanstack/react-router', () => ({ useBlocker: () => ({ status: 'idle', proceed: vi.fn(), reset: vi.fn() }) }))
vi.mock('./file-editor', () => ({
  preloadFileEditor: () => undefined,
  FileEditor: ({ value, onChange }: { value: string; onChange: (v: string) => void }) => (
    <textarea aria-label="File contents" value={value} onChange={(e) => onChange(e.target.value)} />
  ),
}))
vi.mock('./lifecycle', () => ({ isSandboxRunning: () => true }))

import { FilesTab } from './files-tab'
import { readSandboxText, uploadSandboxFile } from '@/server/sandbox'

afterEach(() => { cleanup(); vi.mocked(readSandboxText).mockReset(); vi.mocked(uploadSandboxFile).mockReset() })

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

  it('opens at the filesystem root from the root crumb', async () => {
    await rows()
    expect(screen.getByRole('button', { name: 'Filesystem root' }).textContent).toContain('root')
  })

  it('edits a file and saves it back', async () => {
    vi.mocked(readSandboxText).mockResolvedValue('hello\n')
    vi.mocked(uploadSandboxFile).mockResolvedValue(undefined as never)
    await rows()
    fireEvent.click(screen.getByText('notes.md'))
    const box = await screen.findByLabelText('File contents') as HTMLTextAreaElement
    expect(box.value).toBe('hello\n')
    expect(screen.queryByRole('button', { name: /Save/ })).toBeNull()
    fireEvent.change(box, { target: { value: 'hello world\n' } })
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: /Save/ })) })
    await waitFor(() => expect(uploadSandboxFile).toHaveBeenCalled())
    const [id, path, blob] = vi.mocked(uploadSandboxFile).mock.calls[0]
    expect([id, path]).toEqual(['sbx', '/notes.md'])
    const text = await new Promise<string>((resolve) => {
      const reader = new FileReader()
      reader.onload = () => resolve(String(reader.result))
      reader.readAsText(blob as Blob)
    })
    expect(text).toBe('hello world\n')
    await waitFor(() => expect(screen.queryByRole('button', { name: /Save/ })).toBeNull())
  })

  it('asks before overwriting a file that changed in the sandbox', async () => {
    vi.mocked(readSandboxText).mockResolvedValueOnce('v1').mockResolvedValueOnce('v2 from the sandbox')
    await rows()
    fireEvent.click(screen.getByText('notes.md'))
    fireEvent.change(await screen.findByLabelText('File contents'), { target: { value: 'mine' } })
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: /Save/ })) })
    expect(await screen.findByText('This file changed in the sandbox')).toBeTruthy()
    expect(uploadSandboxFile).not.toHaveBeenCalled()
  })

  it('asks before leaving a file with unsaved edits', async () => {
    vi.mocked(readSandboxText).mockResolvedValue('v1')
    await rows()
    fireEvent.click(screen.getByText('notes.md'))
    fireEvent.change(await screen.findByLabelText('File contents'), { target: { value: 'edited' } })
    fireEvent.click(screen.getByRole('button', { name: 'Back' }))
    expect(await screen.findByText('Discard your changes?')).toBeTruthy()
    expect(screen.getByLabelText('File contents')).toBeTruthy()
  })

  it('treats a file it can no longer read as changed', async () => {
    vi.mocked(readSandboxText).mockResolvedValueOnce('v1').mockRejectedValueOnce(new Error('gone'))
    await rows()
    fireEvent.click(screen.getByText('notes.md'))
    fireEvent.change(await screen.findByLabelText('File contents'), { target: { value: 'mine' } })
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: /Save/ })) })
    expect(await screen.findByText('This file changed in the sandbox')).toBeTruthy()
    expect(uploadSandboxFile).not.toHaveBeenCalled()
  })

  it('keeps typing that happened while a save was in flight', async () => {
    vi.mocked(readSandboxText).mockResolvedValue('v1')
    let finish!: () => void
    vi.mocked(uploadSandboxFile).mockImplementation(() => new Promise<never>((resolve) => { finish = () => resolve(undefined as never) }))
    await rows()
    fireEvent.click(screen.getByText('notes.md'))
    const box = await screen.findByLabelText('File contents') as HTMLTextAreaElement
    fireEvent.change(box, { target: { value: 'v2' } })
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: /Sav/ })) })
    await waitFor(() => expect(uploadSandboxFile).toHaveBeenCalled())
    fireEvent.change(box, { target: { value: 'v2 and more' } })
    await act(async () => { finish() })
    await waitFor(() => expect(screen.getByRole('button', { name: /Save/ })).toBeTruthy())
    expect((screen.getByLabelText('File contents') as HTMLTextAreaElement).value).toBe('v2 and more')
  })
})
