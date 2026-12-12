import { createFileRoute, redirect } from '@tanstack/react-router'

// The raw YAML editor moved into Gateway Config; keep old bookmarks working.
export const Route = createFileRoute('/vault/config')({
    beforeLoad: () => {
        throw redirect({ to: '/gateway/config', replace: true })
    },
})
