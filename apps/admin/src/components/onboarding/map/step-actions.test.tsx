// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { StepActions } from './step-actions'

const f = vi.hoisted(() => ({
  createSession: vi.fn(),
  startTurn: vi.fn(),
  createTarget: vi.fn(),
  updateTarget: vi.fn(),
  createRule: vi.fn(),
  listen: vi.fn(),
  targets: [{ id: 'email-existing', enabled: false }],
  events: [] as { type: string; error: string }[],
}))
vi.mock('@tanstack/react-router', () => ({ useNavigate: () => vi.fn() }))
vi.mock('./map-actions', () => ({
  useMapActions: () => ({
    agent: { id: 'agent-1', name: 'support', model: 'test-model' },
    orgId: 'org-1', email: 'test@example.com', listen: f.listen,
  }),
}))
vi.mock('@/server/agents', () => ({ createSession: f.createSession }))
vi.mock('@/stores/agent-session-store', () => ({
  useAgentSessionStore: {
    getState: () => ({ startTurn: f.startTurn, sessions: { 'session-1': { events: f.events } } }),
  },
}))
vi.mock('@/hooks/observability/use-alerts', () => ({
  useNotificationTargets: () => ({ data: f.targets, isPending: false }),
  useCreateNotificationTarget: () => ({ mutateAsync: f.createTarget }),
  useUpdateNotificationTarget: () => ({ mutateAsync: f.updateTarget }),
  useCreateAlertRule: () => ({ mutateAsync: f.createRule }),
}))
beforeEach(() => {
  vi.clearAllMocks()
  f.events = []
  f.createSession.mockResolvedValue({ session: { id: 'session-1' } })
  f.startTurn.mockResolvedValue(undefined)
  f.updateTarget.mockResolvedValue({})
  f.createRule.mockResolvedValue({})
})
afterEach(cleanup)

function show(stepId: string) {
  render(<QueryClientProvider client={new QueryClient()}><StepActions stepId={stepId} /></QueryClientProvider>)
}

it('returns a failed streamed agent turn to the runnable form', async () => {
  f.startTurn.mockImplementation(async () => {
    f.events = [{ type: 'session.error', error: 'Provider refused the request.' }]
  })
  show('a2')
  fireEvent.click(screen.getByRole('button', { name: 'Run agent' }))
  await waitFor(() => expect(screen.getByText('Provider refused the request.')).toBeTruthy())
  expect(screen.getByRole('button', { name: 'Run agent' })).toBeTruthy()
  expect(screen.queryByText('Running. The map lights when the turn finishes.')).toBeNull()
})

it('enables an existing disabled email destination before attaching the error rule', async () => {
  show('t3')
  fireEvent.click(screen.getByRole('button', { name: 'Email me when errors start' }))
  await waitFor(() => expect(f.createRule).toHaveBeenCalled())
  expect(f.updateTarget).toHaveBeenCalledWith({ id: 'email-existing', enabled: true })
  expect(f.createTarget).not.toHaveBeenCalled()
  expect(f.createRule.mock.calls[0][0]).toMatchObject({ targetIds: ['email-existing'], threshold: 0.05 })
  expect(f.updateTarget.mock.invocationCallOrder[0]).toBeLessThan(f.createRule.mock.invocationCallOrder[0])
})
