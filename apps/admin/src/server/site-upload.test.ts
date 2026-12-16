import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { inventory, uploadSite } from './site-upload'

const rpc = vi.hoisted(() => ({ publishSite: vi.fn(), finalizeSite: vi.fn() }))
vi.mock('./sites', () => ({ getSitesClient: () => rpc }))
const file = (path: string, content = 'hello') =>
  Object.defineProperty(
    new File([content], path.split('/').at(-1)!, { type: 'text/html' }),
    'webkitRelativePath',
    { value: 'build/' + path },
  )
const options = { createOnly: true, slug: 'demo', spa: true, noindex: true }
const slot = {
  path: 'index.html',
  uploadUrl: 'https://assets.example/index.html',
  headers: {
    Host: 'assets.example',
    'Content-Length': '5',
    'If-None-Match': '*',
  },
}
const response = {
  slug: 'demo',
  version: 2,
  finalizeToken: 'once',
  uploads: [slot],
}
beforeEach(() => {
  vi.clearAllMocks()
  rpc.publishSite.mockResolvedValue(response)
  rpc.finalizeSite.mockResolvedValue({
    slug: 'demo',
    version: 2,
    url: 'https://demo.example',
  })
})
afterEach(() => vi.unstubAllGlobals())
it('preserves nested paths and rejects secrets, empty folders and duplicates', () => {
  expect(
    inventory([file('index.html'), file('js/index.html')]).map((a) => a.path),
  ).toEqual(['index.html', 'js/index.html'])
  for (const bad of [
    '.env.prod',
    '.git/config',
    '.evsignore',
    'foo/id_rsa',
    'index.html',
    '../x',
  ])
    expect(() => inventory([file('index.html'), file(bad)])).toThrow()
  expect(() => inventory([file('public/index.html')])).toThrow(/index.html/)
})
it('sends the signed header without credentials and finalizes verified files', async () => {
  const put = vi.fn().mockResolvedValue(new Response(''))
  vi.stubGlobal('fetch', put)
  const result = await uploadSite(
    inventory([file('index.html')]),
    options,
    vi.fn(),
    new AbortController().signal,
  )
  expect(rpc.publishSite.mock.calls[0][0]).toMatchObject({
    slug: 'demo',
    access: 2,
    createOnly: true,
    spaFallback: true,
    files: [
      {
        sizeBytes: 5n,
        sha256:
          '2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824',
      },
    ],
  })
  const init = put.mock.calls[0][1]
  expect(init.credentials).toBe('omit')
  expect(init.headers.get('if-none-match')).toBe('*')
  expect(init.headers.has('host')).toBe(false)
  expect(rpc.finalizeSite.mock.calls[0][0]).toMatchObject({
    version: 2,
    slug: 'demo',
    finalizeToken: 'once',
  })
  expect(result.url).toBe('https://demo.example')
})
it('rejects incomplete plans before uploading and never finalizes a failing PUT', async () => {
  const put = vi.fn().mockResolvedValue(new Response(null, { status: 412 }))
  vi.stubGlobal('fetch', put)
  const publish = () =>
    uploadSite(
      inventory([file('index.html')]),
      options,
      vi.fn(),
      new AbortController().signal,
    )
  rpc.publishSite.mockResolvedValueOnce({ ...response, uploads: [slot, slot] })
  await expect(publish()).rejects.toThrow(/invalid/)
  expect(put).not.toHaveBeenCalled()
  await expect(publish()).rejects.toThrow(/412/)
  expect(rpc.finalizeSite).not.toHaveBeenCalled()
})
