import { createFileRoute, redirect } from '@tanstack/react-router'

// Team moved into Members (pending invitations live there now); keep old bookmarks working.
export const Route = createFileRoute('/settings/team')({
    beforeLoad: () => {
        throw redirect({ to: '/settings/members', replace: true })
    },
})
