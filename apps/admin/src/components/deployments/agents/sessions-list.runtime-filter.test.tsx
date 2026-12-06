// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { AgentSession } from '@/server/agents'
import type { OpenAISession } from '@/server/openai-agents'
import { SessionsList } from './sessions-list'

vi.mock('@tanstack/react-router', () => ({ useNavigate: () => vi.fn() }))
vi.mock('@/hooks/deployments/use-agents', () => ({
  useAgents: () => ({ data: [] }),
  useCancelSession: () => ({ isPending: false, mutateAsync: vi.fn() }),
}))
vi.mock('@/ui/table', () => ({
  ResponsiveTable: ({ data }: { data: Array<{ id: string }> }) => (
    <div data-testid="rows">{data.map((row) => row.id).join(',')}</div>
  ),
}))
vi.mock('@everstack/ui/components', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock('@everstack/utils/functions/datetime', () => ({
  formatTimestamp: () => '',
  formatRelativeTime: () => '',
}))
vi.mock('@/components/layout/shell/toolbar-controls', () => ({ QUIET_BUTTON: '' }))
vi.mock('@/components/layout/shell/list-empty', () => ({
  ListEmpty: ({ title, action }: { title: string; action?: React.ReactNode }) => (
    <div data-testid="empty">
      {title}
      {action}
    </div>
  ),
}))
vi.mock('@/components/deployments/channels/channel-status-badge', () => ({
  PlatformSourceBadge: () => null,
}))

afterEach(cleanup)

const native = {
  id: 'native-1',
  agentId: 'agent-1',
  createdAt: { seconds: 10n },
  totalTokens: 0,
  turnCount: 0,
} as unknown as AgentSession
const openai = {
  id: 'openai-1',
  model: 'gpt-5',
  status: 'running',
  created_at: new Date(20_000).toISOString(),
  environment: { type: 'none' },
} as OpenAISession

describe('SessionsList runtime filter', () => {
  it('lists only the runtime the page filters to', () => {
    const { rerender } = render(
      <SessionsList sessions={[native]} openAISessions={[openai]} runtime="openai" />,
    )
    expect(screen.getByTestId('rows').textContent).toBe('openai-1')

    rerender(<SessionsList sessions={[native]} openAISessions={[openai]} />)
    expect(screen.getByTestId('rows').textContent).toBe('openai-1,native-1')
  })

  it('offers every runtime back when the filter hides every session', () => {
    const onShowAll = vi.fn()
    render(
      <SessionsList sessions={[native]} openAISessions={[]} runtime="openai" onShowAll={onShowAll} />,
    )
    expect(screen.getByTestId('empty').textContent).toContain('No OpenAI sessions')
    fireEvent.click(screen.getByRole('button', { name: 'Show every runtime' }))
    expect(onShowAll).toHaveBeenCalled()
  })

  it('says there are no sessions when there are none at all', () => {
    render(<SessionsList sessions={[]} />)
    expect(screen.getByTestId('empty').textContent).toContain('No sessions yet')
  })
})
