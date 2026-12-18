// @vitest-environment jsdom
import { cleanup, render } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { NavCount } from './deployments-counts'

afterEach(cleanup)

describe('NavCount', () => {
  it('tells a screen reader a Needs you count from a plain count', () => {
    const needs = render(<NavCount count={{ n: 3, needsYou: true }} />)
    expect(needs.container.textContent).toBe('3 need you')
    expect(needs.container.querySelector('.sr-only')?.textContent).toBe(' need you')
    cleanup()
    const plain = render(<NavCount count={{ n: 3, needsYou: false }} />)
    expect(plain.container.textContent).toBe('3')
  })
})
