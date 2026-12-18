import { createFileRoute, redirect } from '@tanstack/react-router'

// Custom models are added per provider, in the provider sheet on Providers.
// This path was a scaffold that nothing links to; keep old bookmarks working.
export const Route = createFileRoute('/deployments/models')({
    beforeLoad: () => {
        throw redirect({ to: '/vault/llm-providers', replace: true })
    },
})
