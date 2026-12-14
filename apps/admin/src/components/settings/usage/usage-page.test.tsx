// @vitest-environment jsdom

import { cleanup, render } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { UsagePage } from './usage-page'

const fixture = vi.hoisted(() => ({
    usage: {
        last_reset: '2026-12-03T00:00:00Z' as string | null,
        requests_in_min: 0,
        total_requests: 12,
        total_tokens: 24,
        total_input_tokens: 17,
        total_output_tokens: 7,
        cache_hits: 1,
        cache_misses: 11,
        estimated_cost_usd: 0.12,
        cache_savings_usd: 0.15,
        unpriced_model_calls: 1 as number | undefined,
        unpriced_cached_calls: 2 as number | undefined,
    },
}))
vi.mock('@/hooks/license/use-license-status', () => ({
    useLicenseStatus: () => ({
        data: {
            usage: fixture.usage,
            gateway: {},
            license: {
                active: true,
                tier: 'build',
                usage_limits: [
                    { type: 'REQUESTS', limit: 10 },
                    { type: 'STORAGE_BYTES', limit: 524288000 },
                    { type: 'RPM', limit: 0 },
                ],
            },
        },
    }),
    useLicenseInfo: () => ({}),
    useRefreshLicense: () => ({}),
}))
vi.mock('@tanstack/react-router', () => ({ useNavigate: () => vi.fn() }))
vi.mock('@/components/layout/shell/page-tabs-trailing', () => ({ PageTabsTrailing: () => null }))
vi.mock('@/components/layout/shell/toolbar-controls', () => ({
    PrimaryAction: () => null,
    QuietIconButton: () => null,
}))
vi.mock('@everstack/ui', () => ({ ui: {} }))
vi.mock('@everstack/ui/rows', () => ({ InfoTip: () => null }))

const initial = { ...fixture.usage }
afterEach(() => {
    cleanup()
    Object.assign(fixture.usage, initial)
})

describe('Gateway usage', () => {
    it('counts a known model subtotal once and shows incomplete savings independently', () => {
        const { container } = render(<UsagePage />)
        const detail = container.querySelector('#cost')!.textContent!
        expect(detail).not.toContain('net cost')
        expect(detail).toContain('$0.12')
        expect(detail).toContain('$0.15')
        expect(detail).toMatch(/1 model call excluded/i)
        expect(detail).toMatch(/2 cached calls excluded/i)
        expect(detail).not.toContain('$0.00')
    })
    it('shows true overage and leaves unobserved limits without a usage percentage', () => {
        const { container } = render(<UsagePage />)
        const limits = container.querySelector('#plan-limits')!.textContent!
        expect(limits).toContain('120.0% used')
        expect(limits).toContain('2 over')
        expect(limits).toContain('500 MiB')
        expect(limits).toContain('Not reported')
        expect(limits).not.toContain('NaN')
        expect(limits).not.toContain('0.0% used · 0 remaining')
    })
    it('distinguishes missing measurements, zero, and less than a cent', () => {
        Object.assign(fixture.usage, {
            estimated_cost_usd: 0.00000002,
            cache_savings_usd: 0,
            unpriced_model_calls: 0,
            unpriced_cached_calls: 0,
            cache_hits: 0,
            cache_misses: 0,
        })
        const { container, rerender } = render(<UsagePage />)
        expect(container.querySelector('#cost')!.textContent).toContain('<$0.0000')
        expect(container.querySelector('#cost')!.textContent).toContain('$0.00')
        expect(container.querySelector('#cache')!.textContent).not.toContain('0.0%')
        Object.assign(fixture.usage, {
            estimated_cost_usd: 0,
            unpriced_model_calls: undefined,
            unpriced_cached_calls: undefined,
        })
        rerender(<UsagePage />)
        expect(container.querySelector('#cost')!.textContent).toMatch(/coverage unavailable/i)
        fixture.usage.last_reset = null
        rerender(<UsagePage />)
        expect(container.querySelector('#cost')!.textContent).not.toContain('$0')
        expect(container.querySelector('#tokens')!.textContent).not.toContain('24 tokens')
    })
})
