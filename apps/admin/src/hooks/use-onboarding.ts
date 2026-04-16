import { useMemo } from 'react'
import { useOnboardingStore } from '@/stores/onboarding-store'
import { useConfiguredProviders } from '@/hooks/vault/use-providers'
import { useApiKeys } from '@/hooks/vault/use-api-keys'
import { useAgents } from '@/hooks/deployments/use-agents'
import { useInstanceHasData } from '@/hooks/use-instance-has-data'

export interface OnboardingStep {
    id: string
    label: string
    description: string
    href: string
    icon: string
    complete: boolean
}

export function useOnboarding() {
    const dismissed = useOnboardingStore((s) => s.dismissed)
    const minimized = useOnboardingStore((s) => s.minimized)
    const celebrationShown = useOnboardingStore((s) => s.celebrationShown)

    // Step 1: LLM Provider configured
    const { data: providersData, isLoading: providersLoading } = useConfiguredProviders()
    const hasProvider = (providersData?.providers?.length ?? 0) > 0
    const hasOpenAI = providersData?.providers?.some(
        (p) => p.catalog?.name === 'openai',
    ) ?? false

    // Step 2: Agent created
    const { data: agents, isLoading: agentsLoading } = useAgents()
    const hasAgent = (agents?.length ?? 0) > 0
    const firstAgentId = agents?.[0]?.id ?? null

    // Step 3: API Key created
    const { data: apiKeys, isLoading: apiKeysLoading } = useApiKeys()
    const hasApiKey = (apiKeys?.length ?? 0) > 0

    // Step 4: Data flowing
    const { hasInstanceData, isLoading: dataLoading } = useInstanceHasData('logs')
    const hasData = hasInstanceData === true

    const isLoading = providersLoading || agentsLoading || apiKeysLoading || dataLoading

    const testHref = firstAgentId
        ? `/deployments/agents/${firstAgentId}/chat`
        : '/deployments/agents'

    const steps: OnboardingStep[] = useMemo(() => [
        {
            id: 'provider',
            label: 'Connect an LLM Provider',
            description: 'Add your OpenAI, Anthropic, or other API key',
            href: '/vault/llm-providers',
            icon: 'hugeicons:ai-lock',
            complete: hasProvider,
        },
        {
            id: 'agent',
            label: 'Create your first Agent',
            description: 'Configure an AI agent with a model and tools',
            href: '/deployments/agents',
            icon: 'ri:apps-ai-line',
            complete: hasAgent || hasData,
        },
        {
            id: 'api-key',
            label: 'Generate an API Key',
            description: 'Create a key to authenticate gateway requests',
            href: '/vault/api-keys',
            icon: 'ph:key-bold',
            complete: hasApiKey,
        },
        {
            id: 'test',
            label: 'Test your Agent',
            description: 'Chat with your agent or call it via API',
            href: testHref,
            icon: 'tabler:logs',
            complete: hasData,
        },
    ], [hasProvider, hasAgent, hasApiKey, hasData, testHref])

    const completedCount = steps.filter((s) => s.complete).length
    const allComplete = completedCount === steps.length
    const isVisible = !dismissed && !allComplete

    return {
        steps,
        completedCount,
        allComplete,
        isVisible,
        minimized,
        dismissed,
        celebrationShown,
        isLoading,
        firstAgentId,
        hasOpenAI,
    }
}
