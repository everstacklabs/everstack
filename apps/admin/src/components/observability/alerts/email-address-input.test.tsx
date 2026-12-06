// @vitest-environment jsdom
import { useState } from 'react'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { EmailAddressInput, addressProblem } from './email-address-input'

afterEach(cleanup)

function Harness({ initial = [], max }: { initial?: string[]; max?: number }) {
    const [addresses, setAddresses] = useState(initial)
    const [draft, setDraft] = useState('')
    return (
        <>
            <EmailAddressInput
                id="to"
                addresses={addresses}
                onChange={setAddresses}
                draft={draft}
                onDraftChange={setDraft}
                max={max}
            />
            <output data-testid="value">{addresses.join('|')}</output>
        </>
    )
}

const field = () => screen.getByRole('textbox') as HTMLInputElement
const value = () => screen.getByTestId('value').textContent

function type(text: string) {
    fireEvent.change(field(), { target: { value: text } })
}

describe('EmailAddressInput', () => {
    it('turns typed text into a chip on Enter and on comma', () => {
        render(<Harness />)
        type('ops@example.com')
        fireEvent.keyDown(field(), { key: 'Enter' })
        type('dev@example.com')
        fireEvent.keyDown(field(), { key: ',' })
        expect(value()).toBe('ops@example.com|dev@example.com')
        expect(field().value).toBe('')
        expect(screen.getByText('2/10')).toBeTruthy()
    })

    it('adds what is left in the field when it loses focus', () => {
        render(<Harness />)
        type('ops@example.com')
        fireEvent.blur(field())
        expect(value()).toBe('ops@example.com')
    })

    it('keeps an invalid entry in the field and says why', () => {
        render(<Harness />)
        type('not-an-address')
        fireEvent.keyDown(field(), { key: 'Enter' })
        expect(value()).toBe('')
        expect(field().value).toBe('not-an-address')
        expect(field().getAttribute('aria-invalid')).toBe('true')
        expect(screen.getByText('"not-an-address" is not an email address.')).toBeTruthy()
    })

    it('splits a pasted list and stops at the cap', () => {
        render(<Harness max={2} />)
        fireEvent.paste(field(), {
            clipboardData: { getData: () => 'a@example.com, b@example.com, c@example.com' },
        })
        expect(value()).toBe('a@example.com|b@example.com')
        expect(screen.getByText('An email target can have at most 2 addresses.')).toBeTruthy()
    })

    it('removes a chip by its button and the last one by Backspace', () => {
        render(<Harness initial={['a@example.com', 'b@example.com', 'c@example.com']} />)
        fireEvent.click(screen.getByRole('button', { name: 'Remove b@example.com' }))
        expect(value()).toBe('a@example.com|c@example.com')
        fireEvent.keyDown(field(), { key: 'Backspace' })
        expect(value()).toBe('a@example.com')
    })
})

describe('addressProblem', () => {
    it('names one invalid entry, counts several, and explains a full list', () => {
        expect(addressProblem({ invalid: ['x'], overflow: [] })).toBe('"x" is not an email address.')
        expect(addressProblem({ invalid: ['x', 'y'], overflow: [] })).toBe('2 entries are not email addresses: x, y.')
        expect(addressProblem({ invalid: [], overflow: ['z@example.com'] })).toBe('An email target can have at most 10 addresses.')
        expect(addressProblem({ invalid: [], overflow: [] })).toBeNull()
    })
})
