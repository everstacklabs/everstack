// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { afterAll, afterEach, beforeAll, expect, it, vi } from 'vitest'
import { AlertSeverity, NotificationTargetType } from '@everstack/proto/everstack/alerts/v1/alerts_pb'
import { Route as Integrations } from '@/routes/settings/integrations'

const alertHooks = vi.hoisted(() => ({
  rules: vi.fn(),
  targets: vi.fn(),
  events: vi.fn(),
}))
const data = vi.hoisted(() => ({
  rules: { data: [] as unknown[] } as Record<string, unknown>,
  targets: { data: [] as unknown[] } as Record<string, unknown>,
}))
const gate = vi.hoisted(() => ({ isBlocked: false, isCE: false }))
const server = vi.hoisted(() => ({ getAlertRule: vi.fn(), updateAlertRule: vi.fn() }))
const link = vi.hoisted(() => vi.fn())

// Keep remote icon loading from scheduling callbacks after jsdom is gone.
vi.mock('@iconify/react', () => ({ Icon: () => null }))
vi.mock('@/hooks/observability/use-alerts', () => ({
  useOrganizationId: () => 'org',
  useAlertRulesQuiet: (active: boolean) => {
    alertHooks.rules(active)
    return { refetch: vi.fn(), ...data.rules }
  },
  useNotificationTargets: () => {
    alertHooks.targets()
    return { refetch: vi.fn(), ...data.targets }
  },
  useAlertEvents: () => {
    alertHooks.events()
    return { data: [] }
  },
  useCreateNotificationTarget: () => ({ mutateAsync: vi.fn(), reset: vi.fn() }),
  useUpdateNotificationTarget: () => ({ mutateAsync: vi.fn() }),
  useDeleteNotificationTarget: () => ({ mutate: vi.fn() }),
  useTestNotificationTarget: () => ({ mutate: vi.fn(), reset: vi.fn() }),
}))
vi.mock('@/server/alerts', async () => {
  const pb = await import('@everstack/proto/everstack/alerts/v1/alerts_pb')
  return {
    AlertSeverity: pb.AlertSeverity,
    NotificationTargetType: pb.NotificationTargetType,
    getAlertRule: server.getAlertRule,
    updateAlertRule: server.updateAlertRule,
    getSlackDestinationAuthorization: vi.fn(),
  }
})
vi.mock('@/hooks/ee/use-feature-gate', () => ({
  useFeatureGate: () => ({ ...gate, isEnabled: !gate.isBlocked, isDev: false, tier: 'pro', upgradeUrl: '/settings/billing' }),
}))
vi.mock('@/hooks/license/use-license-status', () => ({ useLicenseStatus: () => ({ data: {} }) }))
vi.mock('@/hooks/auth', () => ({ useSession: () => ({ data: { authenticated: true, user: { organizations: [{ id: 'org' }] } } }) }))
vi.mock('@/hooks/integrations/use-github', () => ({
  useGitHubInstallations: () => ({ data: [] }),
  useLinkGitHubInstallation: () => ({ mutateAsync: link }),
  useRemoveGitHubInstallation: () => ({ mutate: vi.fn() }),
}))
vi.mock('@/hooks/observability/use-issue-github', () => ({
  useGitHubIssueAccess: () => ({ isPending: false, isError: false, data: { installations: [] } }),
  useRecheckGitHubIssueAccess: () => ({ mutate: vi.fn() }),
}))
vi.mock('@/hooks/deployments/use-agents', () => ({ useAgents: () => ({ data: [] }) }))
vi.mock('@/hooks/deployments/use-channels', () => ({ useChannels: () => ({}), usePlatformChannels: () => ({}) }))

beforeAll(() => {
  vi.stubGlobal('ResizeObserver', class { observe() {} disconnect() {} unobserve() {} })
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
})
afterAll(() => vi.unstubAllGlobals())
afterEach(() => {
  cleanup()
  vi.clearAllMocks()
  data.rules = { data: [] }
  data.targets = { data: [] }
  gate.isBlocked = false
  gate.isCE = false
})

async function renderPage(url = '/settings/integrations') {
  const root = createRootRoute()
  Object.assign(Integrations.options, { getParentRoute: () => root, path: '/settings/integrations', id: '/settings/integrations' })
  const router = createRouter({ routeTree: root.addChildren([Integrations]), history: createMemoryHistory({ initialEntries: [url] }) })
  await router.load()
  render(<QueryClientProvider client={new QueryClient()}><RouterProvider router={router} /></QueryClientProvider>)
  return router
}

const target = (id: string, name: string, minSeverity: AlertSeverity, extra = {}) => ({
  id, name, targetType: NotificationTargetType.SLACK, minSeverity, enabled: true, emailAddresses: [], ...extra,
})
const rule = (id: string, name: string, severity: AlertSeverity, targetIds: string[]) => ({ id, name, severity, enabled: true, targetIds })

it('on a plan without alerts, says so once and never asks for alert data', async () => {
  gate.isBlocked = true
  gate.isCE = true
  await renderPage()
  expect(await screen.findByText('Alerts are not included in the Community plan.')).toBeTruthy()
  expect(screen.queryByText(/Couldn’t/)).toBeNull()
  expect(alertHooks.rules).not.toHaveBeenCalled()
  expect(alertHooks.targets).not.toHaveBeenCalled()
  expect(alertHooks.events).not.toHaveBeenCalled()
}, 20_000)

it('reads a refusal the license did not predict as the plan', async () => {
  data.targets = { error: Object.assign(new Error('[failed_precondition] Alerts is an Enterprise feature'), { code: 9 }) }
  await renderPage()
  expect(await screen.findByText(/Alerts are not included in your plan/)).toBeTruthy()
}, 20_000)

it('says a real failure once with Try again', async () => {
  data.targets = { error: new Error('[unavailable] upstream down') }
  await renderPage()
  expect(await screen.findAllByText('Couldn’t load where your alerts go.')).toHaveLength(1)
  expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy()
}, 20_000)

it('draws the severity rows, the gap and a fix that keeps the rule’s other destinations', async () => {
  data.targets = { data: [target('t-prod', 'Prod alerts', AlertSeverity.WARNING), target('t-oncall', 'Prod on-call', AlertSeverity.CRITICAL)] }
  data.rules = {
    data: [
      rule('r1', 'Error rate', AlertSeverity.WARNING, ['t-prod']),
      rule('r2', 'p95 latency', AlertSeverity.WARNING, ['t-oncall']),
    ],
  }
  // The fresh read holds a destination the page never saw (an agent channel).
  server.getAlertRule.mockResolvedValue({ rule: { targetIds: ['t-oncall', 'agent-channel'] } })
  server.updateAlertRule.mockImplementation(async (p: { targetIds: string[] }) => ({ rule: { targetIds: p.targetIds } }))
  await renderPage()
  expect(await screen.findByText(/has no route/)).toBeTruthy()
  expect(screen.getByText('Info')).toBeTruthy()
  expect(screen.getAllByText('Nothing fires at this level.')).toHaveLength(2)
  fireEvent.click(screen.getByRole('button', { name: /Also send to Prod alerts/ }))
  await waitFor(() => expect(server.updateAlertRule).toHaveBeenCalled())
  expect(server.getAlertRule).toHaveBeenCalledWith({ id: 'r2', tenantId: 'org' })
  expect(server.updateAlertRule).toHaveBeenCalledWith({ id: 'r2', tenantId: 'org', targetIds: ['t-oncall', 'agent-channel', 't-prod'] })
}, 20_000)

it('opens Add destination from a deep link on its kind', async () => {
  data.targets = { data: [target('t-prod', 'Prod alerts', AlertSeverity.WARNING)] }
  data.rules = { data: [rule('r1', 'Spend', AlertSeverity.WARNING, [])] }
  await renderPage('/settings/integrations?integration=google-chat')
  expect(await screen.findByText('New alert destination')).toBeTruthy()
  expect(screen.getByLabelText('Incoming webhook URL')).toBeTruthy()
  expect(screen.getByText('The rule that reaches nobody')).toBeTruthy()
}, 20_000)

it('links the GitHub installation on return, without opening anything', async () => {
  link.mockResolvedValue({ installationId: 42, accountLogin: 'acme', accountType: 'Organization', repositorySelection: 'all' })
  const router = await renderPage('/settings/integrations?installation_id=42&setup_action=install')
  await waitFor(() => expect(link).toHaveBeenCalledWith({ installationId: 42 }))
  expect(await screen.findByText(/is connected/)).toBeTruthy()
  await waitFor(() => expect(router.state.location.search).not.toHaveProperty('installation_id'))
}, 20_000)
