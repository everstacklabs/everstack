// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { FeatureGatedError } from './feature-gated-error'
import { FeatureKey } from '@/config/features'

vi.mock('@/hooks/auth', () => ({ useSignOut: () => ({ mutate: vi.fn(), isPending: false }) }))
vi.mock('@/hooks/ee/use-feature-gate', () => ({ useFeatureGate: () => ({ upgradeUrl: '/settings/billing', isCE: false }) }))
vi.mock('./feature-gate-banner', () => ({ FeatureGateBanner: ({ description }: { description: string }) => <div><span>Upgrade required</span><p>{description}</p></div> }))
vi.mock('@everstack/ui/components', () => ({ Button: ({ children, variant: _variant, ...props }: any) => <button {...props}>{children}</button> }))
vi.mock('@everstack/ui/rows', () => ({ RuleIcon: () => <span /> }))
afterEach(() => { cleanup(); vi.restoreAllMocks() })

it.each([FeatureKey.VOICE, FeatureKey.EVALUATIONS, FeatureKey.PROMPT_MANAGEMENT])('keeps plan denials for %s behind the existing upgrade banner', (featureKey) => {
  render(<FeatureGatedError error={new Error('[failed_precondition] Voice requires a higher plan')} featureKey={featureKey} featureName="Voice" onRetry={vi.fn()} />)
  expect(screen.getByText('Upgrade required')).toBeTruthy()
  expect(screen.getByText("Your current plan doesn't include this feature.")).toBeTruthy()
  expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull()
})

it('uses the list retry state for transport failures', () => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
  const retry = vi.fn()
  render(<FeatureGatedError error={new Error('[unknown] missing trailer')} featureKey={FeatureKey.VOICE} featureName="Voice" onRetry={retry} />)
  expect(screen.getByText("Couldn't load voice")).toBeTruthy()
  expect(screen.queryByText(/missing trailer/)).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(retry).toHaveBeenCalledOnce()
})
