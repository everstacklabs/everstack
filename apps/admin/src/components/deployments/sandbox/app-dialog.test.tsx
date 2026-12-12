// @vitest-environment jsdom
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, expect, it, vi } from 'vitest'
import { DeployAppDialog } from './app-dialog'

vi.mock('@/hooks/auth/use-permissions', () => ({
  usePermissions: () => ({ can: () => true }),
}))
vi.mock('./sandbox-context', () => ({
  useActiveInstance: () => ({
    instance: {
      id: 'primary',
      name: 'shop',
      lifecycleState: 'running',
      status: 'running',
      sessionId: 'session',
    },
  }),
  useSandboxContext: () => ({
    instances: [{ id: 'spare', name: 'second', status: 'running' }],
  }),
}))
vi.mock('./ports-tab', () => ({
  useDetectedPorts: () => ({ data: [{ port: 3030, process: 'Node' }] }),
}))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => '' }))

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})
async function open() {
  let published = false
  const calls = vi.fn(async (_url: string, init: RequestInit) => {
    if (_url.endsWith('?capabilities=1'))
      return Response.json({ enabled: true })
    if (init.method === 'POST') published = true
    if (init.method === 'DELETE') published = false
    return new Response(
      JSON.stringify({
        published,
        port: 3030,
        healthy: true,
        url: 'https://shop.test',
      }),
    )
  })
  vi.stubGlobal('fetch', calls)
  render(
    <QueryClientProvider client={new QueryClient()}>
      <DeployAppDialog sandboxId="primary" />
    </QueryClientProvider>,
  )
  fireEvent.click(await screen.findByRole('button', { name: 'Deploy' }))
  await screen.findByText('Running port')
  return calls
}
it('requires public consent and deploys a detected listener, then unpublishes', async () => {
  const calls = await open()
  fireEvent.click(screen.getByText(/Node.*3030/))
  const button = screen.getByRole('button', {
    name: 'Deploy publicly',
  }) as HTMLButtonElement
  expect(button.disabled).toBe(true)
  fireEvent.click(screen.getByLabelText(/Anyone with/))
  fireEvent.click(button)
  await screen.findByText('Live')
  const post = calls.mock.calls.find((c) => c[1].method === 'POST')!
  expect(post[0]).toBe('/v1/sandbox/instances/primary/app')
  expect(post[1].credentials).toBe('include')
  expect(JSON.parse(String(post[1].body))).toEqual({
    port: 3030,
    health_path: '/',
    keep_running: false,
    public: true,
  })
  fireEvent.click(screen.getByText('Unpublish'))
  fireEvent.click(screen.getByText('Confirm unpublish'))
  await waitFor(() =>
    expect(calls.mock.calls.some((c) => c[1].method === 'DELETE')).toBe(true),
  )
})
it('submits a Git release with explicit pool selection', async () => {
  const calls = await open()
  fireEvent.click(screen.getByText('GitHub'))
  fireEvent.change(screen.getByLabelText('Public GitHub repository'), {
    target: { value: 'https://github.com/demo/app' },
  })
  fireEvent.change(screen.getByLabelText('Unused port'), {
    target: { value: '3001' },
  })
  fireEvent.click(screen.getByText(/Autoscaling/))
  fireEvent.click(screen.getByLabelText('second'))
  fireEvent.click(screen.getByLabelText(/Anyone with/))
  fireEvent.click(screen.getByText('Deploy publicly'))
  await screen.findByText('Live')
  const post = calls.mock.calls.find((c) => c[1].method === 'POST')!
  expect(JSON.parse(String(post[1].body))).toMatchObject({
    port: 3001,
    keep_running: true,
    source: {
      repo: 'https://github.com/demo/app',
      ref: 'HEAD',
      start: 'npm start',
      pool: ['spare'],
      minimum: 1,
    },
  })
})
it('keeps the active Git source and replicas on redeploy and requires a free port', async () => {
  const calls = vi.fn(async (url: string) =>
    url.endsWith('?capabilities=1')
      ? Response.json({ enabled: true })
      : new Response(
          JSON.stringify({
            published: true,
            url: 'https://shop.test',
            port: 3000,
            active_release: 'old',
            targets: [
              { id: 'primary', ready: true },
              { id: 'spare', ready: true },
            ],
            history: [
              {
                id: 'old',
                repo: 'https://github.com/demo/shop',
                ref: 'prod',
                state: 'live',
                port: 3000,
                minimum: 2,
                rpm: 200,
              },
            ],
          }),
        ),
  )
  vi.stubGlobal('fetch', calls)
  render(
    <QueryClientProvider client={new QueryClient()}>
      <DeployAppDialog sandboxId="primary" />
    </QueryClientProvider>,
  )
  fireEvent.click(await screen.findByText('Deploy'))
  fireEvent.click(await screen.findByText('New deployment'))
  expect(screen.queryByText('Running port')).toBeNull()
  expect(screen.getByDisplayValue('https://github.com/demo/shop')).toBeTruthy()
  expect(screen.getByDisplayValue('prod')).toBeTruthy()
  fireEvent.click(screen.getByText(/Autoscaling/))
  expect((screen.getByLabelText('second') as HTMLInputElement).checked).toBe(
    true,
  )
  expect(screen.getByDisplayValue('200')).toBeTruthy()
  fireEvent.change(screen.getByLabelText('Unused port'), {
    target: { value: '3000' },
  })
  fireEvent.click(screen.getByLabelText(/Anyone with/))
  expect(
    (
      screen.getByRole('button', {
        name: 'Deploy publicly',
      }) as HTMLButtonElement
    ).disabled,
  ).toBe(true)
})
it('starts a workspace command with a readiness path and verifies a custom hostname separately', async () => {
  const calls = await open()
  fireEvent.click(screen.getByText('Workspace'))
  for (const [label, value] of [
    ['Unused port', '4100'],
    ['Build command (optional)', 'make'],
    ['Start command', './server'],
    ['Health check path', '/ready'],
  ]) {
    fireEvent.change(screen.getByLabelText(label), { target: { value } })
  }
  fireEvent.click(screen.getByLabelText(/Anyone with/))
  fireEvent.click(screen.getByText('Deploy publicly'))
  fireEvent.click(await screen.findByText('Custom domain'))
  fireEvent.change(screen.getByLabelText('Custom hostname'), {
    target: { value: 'app.example.com' },
  })
  fireEvent.click(screen.getByText('Verify DNS'))
  await screen.findByText('Custom domain')
  expect(
    calls.mock.calls
      .filter((c) => c[1].method === 'POST')
      .map((c) => JSON.parse(String(c[1].body))),
  ).toEqual([
    {
      public: true,
      port: 4100,
      health_path: '/ready',
      keep_running: true,
      source: { build: 'make', start: './server' },
    },
    { domain: 'app.example.com' },
  ])
})

it('hides Deploy when hosting is disabled and never probes an app on page load', async () => {
  const client = new QueryClient()
  const calls = vi.fn(async () => Response.json({ enabled: false }))
  vi.stubGlobal('fetch', calls)
  render(
    <QueryClientProvider client={client}>
      <DeployAppDialog sandboxId="primary" />
    </QueryClientProvider>,
  )
  await waitFor(() =>
    expect(client.getQueryData(['sandbox-app-capability', 'primary'])).toBe(
      false,
    ),
  )
  expect(screen.queryByRole('button', { name: 'Deploy' })).toBeNull()
  expect(calls).toHaveBeenCalledTimes(1)
  expect(calls).toHaveBeenCalledWith(
    '/v1/sandbox/instances/primary/app?capabilities=1',
    expect.objectContaining({ method: 'GET', credentials: 'include' }),
  )
})
