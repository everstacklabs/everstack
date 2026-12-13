// @vitest-environment jsdom
import { render, screen, cleanup } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { create } from '@everstack/client'
import { InferenceReceiptSchema } from '@everstack/proto/everstack/usage/v1/inference_pb'
import { InferenceEstimate } from './inference-estimate'

afterEach(cleanup)

describe('InferenceEstimate', () => {
  it('keeps a signed summary when the transport omits call details', () => {
    const receipt = create(InferenceReceiptSchema, {
      estimatedUsd: 0.013, knownSubtotalUsd: 0.013, callCount: 28,
    })
    render(<InferenceEstimate receipt={receipt} label="Grading" />)
    expect(screen.getByText(/Grading estimate.*\$0.01300/)).toBeTruthy()
    expect(screen.getByText(/28 calls/)).toBeTruthy()
  })
  it('keeps unavailable answers distinct from confirmed zero and legacy cost', () => {
    const { rerender } = render(<InferenceEstimate label="Answer" legacyAmount={0} />)
    expect(screen.getByText('Answer estimate unavailable')).toBeTruthy()
    rerender(<InferenceEstimate label="Answer" legacyAmount={0.02} />)
    expect(screen.getByText(/Answer estimate.*\$0.02000/)).toBeTruthy()
    const receipt = create(InferenceReceiptSchema, { estimatedUsd: 0, callCount: 1 })
    rerender(<InferenceEstimate label="Answer" receipt={receipt} legacyAmount={0.02} />)
    expect(screen.getByText(/Answer estimate.*\$0.00000/)).toBeTruthy()
  })
  it('leaves the total unavailable when a rate is missing', () => {
    const receipt = create(InferenceReceiptSchema, {
      knownSubtotalUsd: 0.00127, unpricedCalls: 1, cacheWrite1hTokens: 4,
      calls: [
        { attemptId: '1', provider: 'one', model: 'actual', estimatedUsd: 0.00127, inputTokens: 7, outputTokens: 2, reason: 'fallback', rateVersion: 'r42' },
        { attemptId: '2', provider: 'two', model: 'other', inputTokens: 4, outputTokens: 2, internal: true },
      ],
    })
    render(<InferenceEstimate receipt={receipt} />)
    expect(screen.getByText(/Known subtotal.*\$0.00127/)).toBeTruthy()
    expect(screen.getByText(/1 unpriced call/)).toBeTruthy()
    expect(screen.getByText(/one.*actual/)).toBeTruthy()
    expect(screen.getByText(/fallback.*r42/)).toBeTruthy()
    expect(screen.getByText(/4.*one-hour/)).toBeTruthy()
    expect(screen.queryByText(/\$0\.00000/)).toBeNull()
  })
  it('distinguishes a free cache hit from missing historical evidence', () => {
    const { rerender } = render(<InferenceEstimate />)
    expect(screen.getByText(/estimate unavailable/i)).toBeTruthy()
    const receipt = create(InferenceReceiptSchema, {
      estimatedUsd: 0, calls: [{ attemptId: 'a', estimatedUsd: 0, source: 'gateway.cache' }],
    })
    rerender(<InferenceEstimate receipt={receipt} />)
    expect(screen.getByText(/Model estimate.*\$0.00000/)).toBeTruthy()
    expect(screen.getByText(/Gateway cache hit/)).toBeTruthy()
  })
})
