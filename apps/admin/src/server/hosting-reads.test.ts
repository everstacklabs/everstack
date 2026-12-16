import { afterEach, expect, it, vi } from 'vitest'
import { listDeployments } from './agent-deployments'
import { listAgents } from './agents'
import { listIssues } from './issues'
import { listStorageConfigs } from './storage'
import { listWorkspaces } from './organizations'
import { databasesEnabled } from './app-services'
import { listSandboxInstances } from './sandbox'
import { sandboxAppCapabilities } from './sandbox-app'
import { getHostingCapabilities } from './sites'

const instance = vi.hoisted(() => ({ url: '' }))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => instance.url }))

afterEach(() => vi.unstubAllGlobals())

it('uses the current authenticated instance for every overview read after a switch', async () => {
  const fetch = vi.fn(async (url: string, _options: RequestInit) => {
    if (/\/(GetHostingCapabilities|ListAgents|ListDeployments|ListStorageConfigs|ListIssues|ListWorkspaces)$/.test(url)) {
      // Empty protobuf message and an OK trailer.
      const trailer = new TextEncoder().encode('grpc-status: 0\r\n')
      return new Response(new Uint8Array([0, 0, 0, 0, 0, 128, 0, 0, 0, trailer.length, ...trailer]), {
        headers: { 'content-type': 'application/grpc-web+proto' },
      })
    }
    return Response.json({ enabled: false })
  })
  vi.stubGlobal('fetch', fetch)
  for (const host of ['alpha', 'bravo']) {
    instance.url = `https://${host}.example.test`
    const signal = new AbortController().signal
    await listSandboxInstances('org', { limit: 8, offset: 8 }, signal)
    await sandboxAppCapabilities('box', signal)
    await databasesEnabled(signal)
    expect((await getHostingCapabilities(signal)).hostingEnabled).toBe(false)
    await listAgents({ tenantId: 'org', limit: 9 }, signal)
    await listDeployments({ tenantId: 'org', agentId: '' }, signal)
    await listStorageConfigs({ tenantId: 'org' }, signal)
    await listIssues({ limit: 1 }, signal)
    await listWorkspaces('org', signal)
    expect(fetch).toHaveBeenCalledTimes(9)
    for (const [url, options] of fetch.mock.calls) {
      expect(new URL(url).origin).toBe(instance.url)
      expect(options.credentials).toBe('include')
    }
    expect(fetch.mock.calls[0][1].signal).toBe(signal)
    expect(JSON.parse(String(fetch.mock.calls[0][1].body))).toEqual({ tenantId: 'org', limit: 8, offset: 8 })
    fetch.mockClear()
  }
})

it('distinguishes a failed capability check from a disabled feature', async () => {
  const signal = new AbortController().signal
  for (const check of [() => sandboxAppCapabilities('box', signal), () => databasesEnabled(signal)]) {
    vi.stubGlobal('fetch', async () => Response.json({ error: 'private' }, { status: 503 }))
    await expect(check()).rejects.toThrow(/Couldn’t/)
    vi.stubGlobal('fetch', async () => Response.json({ enabled: false }))
    const result = await check()
    expect(typeof result === 'boolean' ? result : result.enabled).toBe(false)
  }
})

it.each([new Response(null, { status: 503 }), Response.json({ enabled: 'unknown' })])(
  'retains the original disabled app and database states for a non-listed instance on an unreadable response',
  async (response) => {
    const signal = new AbortController().signal
    vi.stubGlobal('fetch', async () => response.clone())
    expect((await sandboxAppCapabilities('box', signal, false)).enabled).toBe(false)
    expect(await databasesEnabled(signal, false)).toBe(false)
  },
)
