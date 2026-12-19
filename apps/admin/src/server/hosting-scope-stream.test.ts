import { afterEach, expect, it, vi } from 'vitest'

vi.mock('./hosting-policy', () => ({ hostingRequest: (signal: AbortSignal) => ({ signal, headers: { 'x-org': 'o' }, credentials: 'include' }) }))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => 'https://gw.test' }))
const { scopeLogStream, ScopeNotFoundError } = await import('./hosting-scopes')

const echo = { level: 'resource' as const, project_id: 'p1', environment_id: 'e1', kind: 'app', resource_id: 'sb1' }
const line = (id: string) => ({ id, ts: '2026-12-18T10:00:00Z', sandbox_id: 'm1', source: 'app', stream: 'stdout', level: 'info', line: 'a\n\nb' })
const sse = (name: string, data: unknown) => `event: ${name}\ndata: ${JSON.stringify(data)}\n\n`

/** Answers in pieces of `size` bytes, so events and characters are cut anywhere. */
function answer(text: string, size = 7) {
  const bytes = new TextEncoder().encode(text)
  const fetch = vi.fn(async (_: string, __: RequestInit) => new Response(new ReadableStream({
    start(c) {
      for (let i = 0; i < bytes.length; i += size) c.enqueue(bytes.slice(i, i + size))
      c.close()
    },
  })))
  vi.stubGlobal('fetch', fetch)
  return fetch
}
afterEach(() => vi.unstubAllGlobals())

it('names the scope by its ids and hands over whole batches', async () => {
  const fetch = answer(sse('line', line('é1')) + ': heartbeat\n\n' + sse('line', line('2')) + sse('checkpoint', { resume: 't1' }) + sse('line', line('3')) + sse('gap', { reason: 'resync' }))
  const batches: string[][] = []
  await expect(scopeLogStream(new AbortController().signal, echo, { search: 'x' }, (lines) => void batches.push(lines.map((l) => l.id)))).resolves.toBe('gap')
  expect(batches).toEqual([['é1', '2']])
  expect(JSON.parse(fetch.mock.calls[0][1].body as string)).toEqual({ project: 'p1', env: 'e1', kind: 'app', id: 'sb1', search: 'x' })
})

it('says why it ended', async () => {
  const run = () => scopeLogStream(new AbortController().signal, echo, {}, () => {})
  answer(sse('end', { reason: 'access_lost' }))
  await expect(run()).resolves.toBe('access_lost')
  answer('')
  await expect(run()).resolves.toBe('closed')
  vi.stubGlobal('fetch', async () => new Response('{"error":"not found"}', { status: 404 }))
  await expect(run()).rejects.toBeInstanceOf(ScopeNotFoundError)
})

it('says which limit a 429 hit by its code alone', async () => {
  const refusal = async (body: string) => {
    vi.stubGlobal('fetch', async () => new Response(body, { status: 429, headers: { 'Retry-After': '2' } }))
    return scopeLogStream(new AbortController().signal, echo, {}, () => {}).catch((error: unknown) => error)
  }
  expect(await refusal('{"code":"too_many_streams","error":"x"}')).toMatchObject({ status: 429, retryAfter: 2000, code: 'too_many_streams' })
  expect(await refusal('{"code":"history_busy","error":"x"}')).toMatchObject({ code: 'history_busy' })
  for (const body of ['{"error":"Too many live logs are open."}', '{"code":7}', 'null', 'busy']) expect(await refusal(body)).toMatchObject({ status: 429, code: undefined })
})
