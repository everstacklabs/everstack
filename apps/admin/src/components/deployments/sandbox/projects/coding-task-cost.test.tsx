// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import type { CodingTask } from '@/server/sandbox-projects'
import { TaskDetail } from './coding-task'
import { starter } from './project-utils'

const getTask = vi.hoisted(() => vi.fn())
vi.mock('@/server/sandbox-projects', () => ({ projects: { getTask } }))
vi.mock('@/components/providers/model-picker', () => ({ ModelPicker: () => null }))

afterEach(() => {
  cleanup()
  getTask.mockReset()
})

async function show(overrides: Partial<CodingTask>) {
  const project = { ...starter('python'), projectId: 'p', version: 1, head: 1, digest: 'hash', savedAt: '' }
  getTask.mockResolvedValue({
    projectId: 'p', taskId: 't', status: 'passed', baseVersion: 1, createdAt: '2026-10-01T00:00:00Z',
    maxAttempts: 2, cursor: 0, events: [], attempts: [], ...overrides,
  } satisfies CodingTask)
  render(<QueryClientProvider client={new QueryClient()}>
    <TaskDetail project={project} scope="org" taskId="t" canEdit={false} open={vi.fn()} />
  </QueryClientProvider>)
  await screen.findByText('Cost receipt')
}

it('includes the failed sandbox at gross rates and keeps the combined model estimate separate', async () => {
  await show({ model: 'm', attempts: [
    { number: 1, sandboxId: 'a', outcome: 'failed', computeStatus: 'settled', settledComputeUsd: 0.000037, computeSeconds: 2, modelEstimateUsd: 0.001 },
    { number: 2, sandboxId: 'b', outcome: 'passed', computeStatus: 'settled', settledComputeUsd: 0.000037, modelEstimateUsd: 0 },
  ] })
  expect(screen.getByText('Compute before allowances').nextElementSibling?.textContent).toBe('$0.000074')
  expect(screen.getByText('Estimated usage value').nextElementSibling?.textContent).toBe('$0.001074')
  expect(screen.getByText(/Check Billing for actual charges/)).toBeTruthy()
  expect(screen.queryByText(/for 0s/)).toBeNull()
})

it('keeps a new offline task pending before the first runtime receipt', async () => {
  await show({ testOnly: true, status: 'running' })
  expect(screen.getByText('Compute before allowances').nextElementSibling?.textContent).toBe('Pending')
  expect(screen.getByText('Not used')).toBeTruthy()
  expect(screen.queryByText('$0.00')).toBeNull()
})
