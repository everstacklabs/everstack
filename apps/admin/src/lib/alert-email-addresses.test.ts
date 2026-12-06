import { describe, expect, it } from 'vitest'
import {
    MAX_EMAIL_RECIPIENTS,
    addAddresses,
    isEmailAddress,
    splitAddresses,
    summarizeAddresses,
} from './alert-email-addresses'

describe('isEmailAddress', () => {
    it.each([
        'ops@example.com',
        'oncall+alerts@example.co.uk',
        'first.last@sub.example.io',
        'a@b.technology',
        'UPPER@Example.COM',
    ])('accepts %s', (value) => {
        expect(isEmailAddress(value)).toBe(true)
    })

    it.each([
        '',
        'ops',
        'ops@',
        '@example.com',
        'ops@example',
        'ops@example.c',
        'ops@@example.com',
        'ops example@example.com',
        'ops@-example.com',
        'ops@example..com',
        'Ops <ops@example.com>',
        `${'a'.repeat(65)}@example.com`,
    ])('refuses %j', (value) => {
        expect(isEmailAddress(value)).toBe(false)
    })
})

describe('splitAddresses', () => {
    it('splits on commas, semicolons, spaces and new lines', () => {
        expect(splitAddresses('a@x.io, b@x.io;c@x.io\n d@x.io  e@x.io')).toEqual([
            'a@x.io', 'b@x.io', 'c@x.io', 'd@x.io', 'e@x.io',
        ])
    })

    it('unwraps angle brackets from pasted contacts', () => {
        expect(splitAddresses('<ops@example.com>')).toEqual(['ops@example.com'])
    })
})

describe('addAddresses', () => {
    it('adds valid addresses and reports the invalid ones', () => {
        const result = addAddresses([], 'ops@example.com, nope, dev@example.com')
        expect(result.addresses).toEqual(['ops@example.com', 'dev@example.com'])
        expect(result.invalid).toEqual(['nope'])
        expect(result.overflow).toEqual([])
    })

    it('drops duplicates regardless of case', () => {
        const result = addAddresses(['Ops@Example.com'], 'ops@example.com OPS@EXAMPLE.COM')
        expect(result.addresses).toEqual(['Ops@Example.com'])
        expect(result.invalid).toEqual([])
    })

    it(`stops at ${MAX_EMAIL_RECIPIENTS} addresses`, () => {
        const pasted = Array.from({ length: 12 }, (_, i) => `u${i}@example.com`).join(',')
        const result = addAddresses([], pasted)
        expect(result.addresses).toHaveLength(MAX_EMAIL_RECIPIENTS)
        expect(result.overflow).toEqual(['u10@example.com', 'u11@example.com'])
    })

    it('honours a lower cap', () => {
        const result = addAddresses(['a@example.com'], 'b@example.com', 1)
        expect(result.addresses).toEqual(['a@example.com'])
        expect(result.overflow).toEqual(['b@example.com'])
    })

    it('leaves the input list untouched', () => {
        const current = ['a@example.com']
        addAddresses(current, 'b@example.com')
        expect(current).toEqual(['a@example.com'])
    })
})

describe('summarizeAddresses', () => {
    it('returns the first address and the count of the rest', () => {
        expect(summarizeAddresses(['a@x.io', 'b@x.io', 'c@x.io'])).toEqual({ first: 'a@x.io', more: 2 })
        expect(summarizeAddresses(['a@x.io'])).toEqual({ first: 'a@x.io', more: 0 })
    })

    it('ignores blank entries and handles an empty list', () => {
        expect(summarizeAddresses([' ', 'b@x.io'])).toEqual({ first: 'b@x.io', more: 0 })
        expect(summarizeAddresses([])).toBeNull()
    })
})
