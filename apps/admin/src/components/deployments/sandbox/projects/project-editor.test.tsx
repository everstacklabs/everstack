// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { Project } from '@/server/sandbox-projects'
import { ProjectEditor } from './project-editor'
import { starter } from './project-utils'

const save = vi.hoisted(() => vi.fn())
vi.mock('@/server/sandbox-projects', () => ({ projects: { save } }))
vi.mock('@/lib/shiki', () => ({ loadCodeTokenizer: async () => null }))
vi.mock('@tanstack/react-router', async (actual) => ({
  ...await actual<typeof import('@tanstack/react-router')>(),
  useBlocker: () => ({ status: 'idle' }),
}))

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  HTMLElement.prototype.scrollIntoView ??= vi.fn()
})
afterEach(() => {
  cleanup()
  save.mockReset()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

function open(project?: Project) {
  const onSaved = vi.fn()
  const onCancel = vi.fn()
  render(<QueryClientProvider client={new QueryClient()}>
    <ProjectEditor project={project} onSaved={onSaved} onCancel={onCancel} />
  </QueryClientProvider>)
  return { onSaved, onCancel }
}
const click = (name: string | RegExp) => fireEvent.click(screen.getByRole('button', { name }))
const source = () => screen.getByLabelText('Project source') as HTMLTextAreaElement
const change = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } })

it('switches files, follows a test rename and saves the edited source and relative paths', async () => {
  const { onSaved } = open()
  save.mockResolvedValue({ projectId: 'saved' })
  expect((screen.getByRole('button', { name: 'Save project' }) as HTMLButtonElement).disabled).toBe(true)
  change('Project name', 'Addition')
  change('Project source', 'def add(a, b): return a + b')
  click(/test.py Test/)
  expect(source().value).toContain('assert')
  click('Rename file')
  expect(document.activeElement).toBe(screen.getByLabelText('Relative path'))
  change('Relative path', '')
  change('Relative path', 'tests/test_math.py')
  click(/numbers_demo.py/)
  expect(source().value).toContain('a + b')
  click('Add file')
  expect(document.activeElement).toBe(screen.getByLabelText('Relative path'))
  change('Relative path', 'README.md')
  change('Project source', 'Run the tests')
  click('Save project')
  await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1))
  expect(save.mock.calls[0][0]).toMatchObject({
    name: 'Addition', testPath: 'tests/test_math.py',
    files: [{ path: 'numbers_demo.py', content: 'def add(a, b): return a + b' },
      { path: 'tests/test_math.py' }, { path: 'README.md', content: 'Run the tests' }],
  })
})

it('imports over the samples only and rejects duplicate names without losing work', async () => {
  open()
  const file = (name: string) => Object.assign(new File(['code'], name), {
    arrayBuffer: async () => new TextEncoder().encode('code').buffer,
  })
  const picker = screen.getByLabelText('Import project files')
  fireEvent.change(picker, { target: { files: [file('source.py'), file('test_app.py')] } })
  const list = within(screen.getByRole('group', { name: 'Project files' }))
  expect(await list.findByText('test_app.py')).toBeTruthy()
  expect(list.queryByText('numbers_demo.py')).toBeNull()
  expect(list.getByRole('button', { name: /test_app.py Test/ })).toBeTruthy()
  fireEvent.change(picker, { target: { files: [file('source.py')] } })
  expect((await screen.findByRole('alert')).textContent).toContain('unique names')
  expect(list.getByText('source.py')).toBeTruthy()
})

it('requires confirmation to discard unsaved work or remove a file', async () => {
  const { onCancel } = open()
  change('Project name', 'Addition')
  click('Remove file')
  click('Cancel')
  expect(screen.getByText('numbers_demo.py')).toBeTruthy()
  click('Discard')
  expect(onCancel).not.toHaveBeenCalled()
  click('Discard changes')
  expect(onCancel).toHaveBeenCalledTimes(1)
})

it('keeps the project name fixed and saves a new head when editing an older version', async () => {
  const project = { ...starter('node'), name: 'Tools', version: 1, head: 4, digest: '', savedAt: '', projectId: 'id' }
  open(project)
  expect((screen.getByLabelText('Project name') as HTMLInputElement).disabled).toBe(true)
  change('Project source', 'module.exports = {}')
  click('Save as v5')
  await waitFor(() => expect(save).toHaveBeenCalledTimes(1))
  expect(save.mock.calls[0][2]).toEqual(project)
})
