// @vitest-environment jsdom

import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen } from '@testing-library/react'
import { RecentSessions } from './recent-sessions'

vi.mock('@tanstack/react-router', () => ({
  Link: ({
    to,
    params,
    search,
    children,
    ...rest
  }: {
    to: string
    params?: Record<string, string>
    search?: Record<string, string | undefined>
    children: React.ReactNode
  }) => {
    let href = to
    for (const [k, v] of Object.entries(params ?? {})) href = href.replace(`$${k}`, v)
    if (search?.session) href += `?session=${search.session}`
    return (
      <a href={href} {...rest}>
        {children}
      </a>
    )
  },
}))

vi.mock('@everstack/ui/icons', () => ({ Iconify: { Icon: () => null } }))

vi.mock('@/hooks/deployments/use-agents', () => ({
  useAgents: () => ({ data: [{ id: 'agent-1', name: 'Support triage' }] }),
}))

vi.mock('@tanstack/react-query', () => ({
  useQuery: () => ({
    isLoading: false,
    data: {
      sessions: [
        { id: 's-1', agentId: 'platform', summary: 'List my agents', turnCount: 1 },
        { id: 's-2', agentId: 'agent-1', summary: 'hey', turnCount: 7 },
      ],
    },
  }),
}))

afterEach(cleanup)

describe('RecentSessions', () => {
  // The assistant's hidden agent is not in the agents list, so its sessions
  // used to read "Unknown agent" and open an agent page that is not there.
  it('labels the assistant’s sessions and reopens them in its chat', () => {
    render(<RecentSessions platformAgentId="platform" />)
    const assistant = screen.getByText('List my agents').closest('a')
    expect(assistant?.getAttribute('href')).toBe('/chat?session=s-1')
    expect(assistant?.textContent).toContain('Assistant')
    expect(screen.queryByText(/Unknown agent/)).toBeNull()
  })

  it('opens an agent’s session on that agent', () => {
    render(<RecentSessions platformAgentId="platform" />)
    const own = screen.getByText('hey').closest('a')
    expect(own?.getAttribute('href')).toBe('/deployments/agents/agent-1/chat')
    expect(own?.textContent).toContain('Support triage')
  })
})
