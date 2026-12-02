// @vitest-environment jsdom

import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { ApprovalToolCallDetails } from './inline-approval-card'

afterEach(cleanup)

describe('approval tool full arguments', () => {
  it('is collapsed by default and renders exact arguments as text', () => {
    const raw = '{"payload":"<img src=x onerror=alert(1)>","count":2}'
    const { container } = render(
      <ApprovalToolCallDetails
        toolCall={{
          toolCallId: 'tool-1',
          toolName: 'custom_tool',
          toolArgs: raw,
        }}
      />,
    )

    expect(screen.getByText('Show full arguments')).toBeTruthy()
    expect(container.querySelector('pre')?.textContent).toBe(raw)
    expect(container.querySelector('details')?.hasAttribute('open')).toBe(false)
    expect(container.querySelector('img')).toBeNull()
  })
})
