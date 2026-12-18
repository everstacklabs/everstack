// @vitest-environment jsdom
import { render, cleanup, fireEvent } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { inputParts, inputPreview, readable } from './results'
import { InputDetails } from './input-details'

afterEach(cleanup)

describe('structured input in results', () => {
  it('keeps reference material separate from the question without changing the source', () => {
    const value = Object.freeze({
      content: 'Can I cancel?',
      context: 'Refunds are prorated.',
    })
    expect(inputPreview(value)).toBe('Can I cancel?')
    const { getByText } = render(<InputDetails value={value} />)
    const toggle = getByText('View context')
    const details = toggle.closest('details')!
    expect(details.open).toBe(false)
    fireEvent.click(toggle)
    expect(details.open).toBe(true)
    expect(getByText(value.context)).toBeTruthy()
    expect(readable(value)).toBe(JSON.stringify(value, null, 2))
  })

  it('shows the full conversation and preserves additional fields in review', () => {
    const value = {
      messages: [
        { role: 'system', content: 'Answer briefly' },
        { role: 'user', content: 'Which plan?' },
      ],
      filters: { enabled: false, limit: 0 },
      locale: 'en',
    }
    expect(inputPreview(value)).toBe(
      'system · Answer briefly\nuser · Which plan?',
    )
    const { container } = render(<InputDetails value={value} expanded />)
    expect(container.querySelector('details')).toBeNull()
    expect(container.textContent).toContain('"enabled": false')
    expect(container.textContent).toContain('"limit": 0')
    expect(container.textContent).toContain('en')
  })

  it('retains false and zero, and leaves unfamiliar and tool inputs intact', () => {
    expect(inputParts({ input: 0, first: false })).toEqual({
      preview: '0',
      fields: [['first', false]],
    })
    expect(inputPreview({ question: false, context: 'look up' })).toBe('false')
    expect(inputPreview({ prompt: '', query: 'Q' })).toBe('Q')
    expect(inputPreview({ content: '', context: 'supplied' })).toContain(
      'supplied',
    )
    expect(
      inputPreview({
        role: 'assistant',
        content: 'check',
        tool_calls: [{ id: 'call_1' }],
      }),
    ).toContain('call_1')
    expect(inputPreview({ first: 1, second: 2 })).toContain('second')
    expect(inputPreview(null)).toBe('')
    expect(
      render(<InputDetails value={{ text: 'No extra fields' }} />).container
        .childElementCount,
    ).toBe(0)
  })
})
