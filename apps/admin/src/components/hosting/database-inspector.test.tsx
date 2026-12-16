// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import type { AppDatabase } from '@/server/app-services'
import { DatabaseInspector } from './database-inspector'

vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => 'https://gw.example.test' }))

const db: AppDatabase = { id: 'db1', name: 'cache', kind: 'redis', status: 'ready', linked_apps: [] }
const reply = (columns: string[], rows: (string | null)[][], next_cursor?: string) =>
  Response.json({ columns, rows, next_cursor })

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

it('keeps Redis key tokens and cursors in POST bodies, aborts the previous key and ignores a late reply', async () => {
  let finish!: (response: Response) => void
  let signal: AbortSignal | undefined
  const http = vi.fn(async (_url: string, init: RequestInit) => {
    const { action, key, cursor } = JSON.parse(String(init.body))
    if (action === 'keys') return cursor ? reply(['Key', 'Token'], [])
      : reply(['Key', 'Token'], [['first', 'private-1'], ['second', 'private-2']], 'private-cursor')
    if (key === 'private-1') {
      signal = init.signal!
      return new Promise<Response>((resolve) => { finish = resolve })
    }
    return reply(['Type', 'TTL', 'Value'], [['string', '-1', 'second sample']])
  })
  vi.stubGlobal('fetch', http)
  render(<DatabaseInspector db={db} />)
  fireEvent.click(await screen.findByRole('button', { name: 'second' }))
  expect(signal?.aborted).toBe(true)
  const value = await screen.findByText('second sample')
  expect(value.closest('[data-ph-block]')).toBeTruthy()
  expect(screen.getByText('No expiry')).toBeTruthy()
  await act(async () => finish(reply(['Type', 'TTL', 'Value'], [['hash', '55', 'late reply']])))
  expect(screen.queryByText('late reply')).toBeNull()
  expect(document.body.innerHTML).not.toContain('private-')
  fireEvent.click(screen.getByText('Next keys'))
  await screen.findByText('No keys found.')
  expect(screen.queryByText('second sample')).toBeNull()
  expect(screen.getByText('First keys')).toBeTruthy()
  expect(JSON.parse(String(http.mock.calls.at(-1)?.[1].body))).toEqual({ action: 'keys', cursor: 'private-cursor' })
  for (const [url, init] of http.mock.calls) {
    expect(url).toBe('https://gw.example.test/v1/sandbox/app-services/db1/inspect')
    expect(init).toMatchObject({ method: 'POST', cache: 'no-store', redirect: 'error' })
  }
})

it('distinguishes null and empty cells and retries a selected table without putting its name into the URL', async () => {
  let attempts = 0
  const http = vi.fn(async (_url: string, init: RequestInit) => {
    const { action, table } = JSON.parse(String(init.body))
    if (action === 'tables') return reply(['Schema', 'Table'], [['public', 'a'], ['shop', 'orders and sales']])
    if (table === 'a') return reply(['Message'], [['First sample']])
    if (++attempts === 1) return Response.json({ error: 'private detail' }, { status: 500 })
    return reply(['Empty', 'Customer'], [['', null]])
  })
  vi.stubGlobal('fetch', http)
  render(<DatabaseInspector db={{ ...db, kind: 'postgres' }} />)
  await screen.findByText('First sample')
  fireEvent.change(screen.getByRole('combobox'), { target: { value: '1' } })
  await screen.findByText('Couldn’t read this sample.')
  expect(document.body.innerHTML).not.toContain('private detail')
  expect(screen.queryByText('First sample')).toBeNull()
  fireEvent.click(screen.getByText('Try again'))
  await screen.findByText('NULL')
  expect(screen.getByText('Empty', { selector: 'em' })).toBeTruthy()
  const [url, init] = http.mock.calls.at(-1)!
  expect(new URL(url).search).toBe('')
  expect(JSON.parse(String(init.body))).toEqual({ action: 'rows', schema: 'shop', table: 'orders and sales' })
})
