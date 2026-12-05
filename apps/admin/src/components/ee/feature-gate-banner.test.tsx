// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { captureEvent } from '@/lib/posthog'
import { FeatureGateBanner, FeatureGateInfoBanner } from './feature-gate-banner'
vi.mock('@/hooks/license/use-license-status', () => ({
  useLicenseStatus: () => ({ data: { license: { tier: 'basic' } } }),
}))
vi.mock('@/lib/posthog', () => ({ captureEvent: vi.fn() }))
afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

it.each(['full', 'info'])(
  'reports %s gate impressions once and billing clicks',
  (kind) => {
    const banner =
      kind === 'full' ? (
        <FeatureGateBanner
          featureName="alerts"
          description="Alert rules"
          requiredTier="Build"
          upgradeUrl="/settings/billing"
        />
      ) : (
        <FeatureGateInfoBanner
          featureName="audit_logs"
          message="Upgrade for more history"
          upgradeUrl="https://everstack.ai/pricing"
        />
      )
    const limit = kind === 'full' ? 'alerts' : 'audit_logs'
    const { rerender } = render(banner)
    rerender(banner)
    expect(captureEvent).toHaveBeenCalledTimes(1)
    expect(captureEvent).toHaveBeenCalledWith('limit_prompt_shown', {
      limit,
      plan: 'basic',
    })
    screen
      .getByRole('link')
      .addEventListener('click', (event) => event.preventDefault())
    fireEvent.click(screen.getByRole('link'))
    expect(captureEvent).toHaveBeenLastCalledWith('limit_prompt_clicked', {
      limit,
      plan: 'basic',
    })
  },
)
