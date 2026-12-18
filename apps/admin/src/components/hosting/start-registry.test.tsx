// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { StartPalette } from './start-palette'
import { pastedStart, startChoices, startEntries, startPageViews, starts, type StartContext } from './start-registry'

vi.mock('@tanstack/react-router', async (load) => ({
  ...await load<typeof import('@tanstack/react-router')>(),
  useNavigate: () => vi.fn(),
}))

const context: StartContext = {
  inside: false,
  caps: { enabled: true, redesign: true, write: true, production: true, place: true, remove: true, feature: () => false },
}

const common = [
  ['GitHub repository', 'Deploy from a branch, tag or commit', 'github'],
  ['Docker image', 'Run an image from any registry', undefined],
  ['Docker Compose import', 'Import services from a Compose file', undefined],
  ['Database', 'Postgres or Redis', 'database'],
  ['Template', 'An app and its database', undefined],
  ['Worker', 'Run in the background without an address', undefined],
  ['Website', 'A static site from a repository', undefined],
  ['Function', 'An endpoint that runs on request', undefined],
  ['File storage', 'A bucket for uploads and files', undefined],
  ['Sandbox', 'A machine with a shell', 'sandbox'],
  ['Agent', 'An AI agent with its own address', undefined],
]

function snapshot(inside: boolean) {
  return starts(inside).map(({ title, detail, icon, page }) => {
    expect(icon).toBeTruthy()
    return [title, detail, page?.kind]
  })
}

it('keeps the first-project cards and Add rows in the original order', () => {
  expect(snapshot(false)).toEqual([...common,
    ['Start from something that exists', 'Choose a resource outside projects', 'existing'],
    ['Empty project', 'Name it now, add things later', 'empty'],
  ])
  expect(snapshot(true)).toEqual([...common,
    ['Add an existing one', 'Choose a resource outside projects', 'existing'],
    ['Empty service', 'Choose the source later', undefined],
  ])
  expect(new Set(startEntries.map(({ id }) => id)).size).toBe(startEntries.length)
  expect(startChoices(context).filter((row) => row.group === 'more').map((row) => row.id))
    .toEqual(['function', 'file-storage', 'sandbox', 'agent', 'existing', 'empty-service'])
})

it('keeps exact paste matches separate from search and leaves image and Compose imports unavailable', () => {
  expect(pastedStart('https://github.com/Org/Web.git', context)).toMatchObject({
    title: 'Deploy Org/Web', page: { kind: 'configure', repo: { fullName: 'Org/Web' } },
  })
  expect(pastedStart('https://github.com.example.test/Org/Web', context)).toBeUndefined()
  expect(pastedStart('ghcr.io/org/web:latest', context)?.page).toBeUndefined()
  expect(startChoices(context, 'compose').map((row) => [row.title, row.page])).toEqual([['Docker Compose import', undefined]])
  expect(startChoices(context, 'database').map((row) => row.title)).toEqual(['Database', 'Template', 'Postgres', 'Redis'])
})

it('uses the same write and placement restrictions for regular, pasted and search results', () => {
  const member = { inside: false, caps: { ...context.caps, production: false, place: false } }
  expect(startChoices(member, 'empty')[0].disabled).toBeUndefined()
  expect(startChoices(member, 'github')[0].disabled).toBe('Owner or admin required')
  expect(pastedStart('github.com/org/web', member)?.disabled).toBe('Owner or admin required')
  expect(startChoices(member, 'postgres').find((row) => row.page?.kind === 'provision')?.disabled).toBe('Owner or admin required')
  expect(startChoices({ ...member, caps: { ...member.caps, write: false } }, 'empty')[0].disabled).toBe('Read only')
})

declare module './start-registry' {
  interface StartPages {
    sample: { label: string }
  }
}

it('dispatches a feature page with its own typed payload and no palette change', () => {
  const close = vi.fn()
  const allowed = (c: StartContext) => c.caps.feature('workers')
  startPageViews.sample = {
    allowed,
    view: ({ page, next }) => (
      <button onClick={() => next({ kind: 'sample', label: 'Next step' })}>{page.label}</button>
    ),
  }
  startEntries.push({
    id: 'sample', owner: 'test', order: 1, group: 'main', title: () => 'Sample', detail: () => 'Test',
    icon: <span />, page: () => ({ kind: 'sample', label: 'Example' }),
    disabled: (c) => allowed(c) ? undefined : 'Unavailable',
  })
  try {
    const legacy = { ...context.caps, feature: undefined }
    const enabled = { ...context.caps, feature: () => true }
    expect(starts(false, legacy)[0].disabled).toBe('Unavailable')
    expect(starts(false, enabled)[0].disabled).toBeUndefined()
    const { rerender } = render(<StartPalette caps={legacy} onClose={close} />)
    expect(screen.getByText('Sample').closest('button')!.disabled).toBe(true)
    rerender(<StartPalette caps={enabled} onClose={close} />)
    fireEvent.click(screen.getByText('Sample'))
    fireEvent.click(screen.getByRole('button', { name: 'Example' }))
    expect(screen.getByRole('button', { name: 'Next step' })).toBeTruthy()
    rerender(<StartPalette caps={{ ...enabled, feature: () => false }} onClose={close} />)
    expect(screen.queryByRole('button', { name: 'Next step' })).toBeNull()
    expect(screen.getByRole('alert').textContent).toContain('Your access changed')
    rerender(<StartPalette caps={enabled} onClose={close} />)
    expect(screen.getByRole('button', { name: 'Next step' })).toBeTruthy()
    rerender(<StartPalette caps={{ ...enabled, place: false }} onClose={close} />)
    expect(screen.getByRole('alert').textContent).toContain('Your access changed')
  } finally {
    cleanup()
    startEntries.pop()
    delete startPageViews.sample
  }
})
