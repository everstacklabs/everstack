import { createFileRoute, redirect } from '@tanstack/react-router'

// Instances were removed; keep old bookmarks working.
export const Route = createFileRoute('/deployments/troopers')({
    beforeLoad: () => {
        throw redirect({ to: '/deployments/agents', replace: true })
    },
})
