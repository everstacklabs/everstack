// @vitest-environment jsdom

import { renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useOnboardingStore } from '@/stores/onboarding-store'
import { resolveCurrentStep, useOnboarding } from './use-onboarding'

let providers: { catalog: { name: string } }[] = []
let apiKeys: { id: string }[] = []

vi.mock('@/hooks/vault/use-providers', () => ({
  useConfiguredProviders: () => ({ data: { providers }, isLoading: false }),
}))
vi.mock('@/hooks/vault/use-api-keys', () => ({
  useApiKeys: () => ({ data: apiKeys, isLoading: false }),
}))
vi.mock('@/hooks/deployments/use-agents', () => ({
  useAgents: () => ({ data: [], isLoading: false }),
}))
vi.mock('@/hooks/use-instance-has-data', () => ({
  useInstanceHasData: () => ({ hasInstanceData: false }),
}))

describe('useOnboarding launch steps', () => {
  beforeEach(() => {
    providers = []
    apiKeys = []
    useOnboardingStore.setState({ selectedPath: null, hydrated: true })
  })

  it('starts the gateway path with the provider key, with no density step', () => {
    useOnboardingStore.setState({ selectedPath: 'gateway' })
    const { result } = renderHook(() => useOnboarding())
    expect(result.current.launchSteps.map((s) => s.id)).toEqual([
      'provider',
      'api-key',
      'test',
    ])
  })

  it('drops the density step from the agent path too', () => {
    useOnboardingStore.setState({ selectedPath: 'agent' })
    const { result } = renderHook(() => useOnboarding())
    expect(result.current.launchSteps.map((s) => s.id)).toEqual([
      'provider',
      'agent',
      'sandbox',
      'api-key',
      'test',
    ])
  })

  it('counts progress over the remaining steps', () => {
    providers = [{ catalog: { name: 'groq' } }]
    apiKeys = [{ id: 'k1' }]
    useOnboardingStore.setState({ selectedPath: 'gateway' })
    const { result } = renderHook(() => useOnboarding())
    expect(result.current.launchCompletedCount).toBe(2)
    expect(result.current.launchSteps).toHaveLength(3)
    expect(result.current.launchAllComplete).toBe(false)
    expect(result.current.testModel?.model).toBe('@groq/llama-3.1-8b-instant')
  })
})

describe('resolveCurrentStep', () => {
  const steps = [
    { id: 'provider', complete: true },
    { id: 'api-key', complete: false },
    { id: 'test', complete: false },
  ]

  it('honours a step pinned in the URL', () => {
    expect(resolveCurrentStep(steps, 'test')?.id).toBe('test')
  })

  it('falls back to the first incomplete step for a stale density link', () => {
    expect(resolveCurrentStep(steps, 'density')?.id).toBe('api-key')
  })

  it('lands on the last step once everything is complete', () => {
    const done = steps.map((s) => ({ ...s, complete: true }))
    expect(resolveCurrentStep(done, 'density')?.id).toBe('test')
  })
})
