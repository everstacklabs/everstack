// @vitest-environment jsdom
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { WorkerOutput } from './worker-output'

const http = vi.fn<typeof fetch>()
const listeners: Array<(shown: boolean) => void> = []
const output = (id: string, lines: string[]) => Response.json({
  enabled: true,
  rows: lines.map((line) => ({ sandbox_id: id, line, stream: 'stdout', command: 'private' })),
})

beforeEach(() => {
  vi.stubGlobal('fetch', http)
  vi.stubGlobal('IntersectionObserver', class {
    constructor(callback: (entries: { isIntersecting: boolean }[]) => void) {
      listeners.push((isIntersecting) => callback([{ isIntersecting }]))
    }
    observe() {}
    disconnect() {}
  })
})

afterEach(() => {
  cleanup()
  listeners.length = 0
  vi.unstubAllGlobals()
  http.mockReset()
})

it('reads once on visibility, renders five safe lines in order and excludes them from replay', async () => {
  http.mockResolvedValue(output('job', ['five', 'TOKEN=private', 'three', 'two', 'one', 'older']))
  const { container } = render(<WorkerOutput id="job" />)
  listeners[0](false)
  expect(http).not.toHaveBeenCalled()
  listeners[0](true)
  await screen.findByText('five')
  const [url, options] = http.mock.calls[0]
  expect(String(url)).toContain('/v1/sandbox/job/logs/history?direction=older&limit=5')
  expect(options).toMatchObject({ credentials: 'include', cache: 'no-store' })
  expect(container.firstElementChild?.hasAttribute('data-ph-block')).toBe(true)
  expect(container.textContent).toBe('onetwothreeTOKEN=[redacted]five')
  listeners[0](false)
  listeners[0](true)
  await act(async () => {})
  expect(http).toHaveBeenCalledOnce()
})

it('keeps structured output and recorder redactions readable one line at a time', async () => {
  const lines = [
    'level=info msg="order sent"', '{"level":"info","msg":"ok"}', 'GET https://example.com/orders 200',
    'token=[REDACTED] status=ok', 'done',
  ]
  http.mockResolvedValue(output('job', ['done\nsecond line', ...lines.slice(0, -1).reverse()]))
  const { container } = render(<WorkerOutput id="job" />)
  listeners[0](true)
  await screen.findByText('done')
  expect(Array.from(container.querySelectorAll('span'), (row) => row.textContent)).toEqual(lines)
})

it('serializes history scans and skips a queued worker that left the viewport', async () => {
  let resolve!: (value: Response) => void
  http.mockImplementationOnce(() => new Promise((done) => { resolve = done }))
  http.mockResolvedValueOnce(output('two', ['second']))
  render(<><WorkerOutput id="one" /><WorkerOutput id="two" /></>)
  listeners.forEach((show) => show(true))
  await waitFor(() => expect(http).toHaveBeenCalledOnce())
  listeners[1](false)
  resolve(output('one', ['first']))
  await screen.findByText('first')
  expect(http).toHaveBeenCalledOnce()
  listeners[1](true)
  await screen.findByText('second')
  expect(http).toHaveBeenCalledTimes(2)
})

it('does not retry a busy scan or render an error body', async () => {
  http.mockResolvedValue(Response.json({ error: 'private' }, { status: 429 }))
  render(<WorkerOutput id="job" />)
  await act(async () => listeners[0](true))
  expect(http).toHaveBeenCalledOnce()
  expect(screen.getByText('Background worker')).toBeTruthy()
  expect(document.body.textContent).not.toContain('private')
})

it('cancels on unmount and ignores system rows, unrelated sandboxes and commands', async () => {
  http.mockResolvedValue(Response.json({ enabled: true, rows: [
    { sandbox_id: 'job', line: 'private', stream: 'system' },
    { sandbox_id: 'another', line: 'private', stream: 'stdout' },
    { sandbox_id: 'job', line: 'safe', stream: 'stderr', command: 'private' },
  ] }))
  const { unmount } = render(<WorkerOutput id="job" />)
  listeners[0](true)
  await screen.findByText('safe')
  expect(document.body.textContent).not.toContain('private')
  unmount()
  expect(http.mock.calls[0][1]?.signal?.aborted).toBe(true)
})
