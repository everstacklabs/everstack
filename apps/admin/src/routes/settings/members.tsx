import { createFileRoute } from '@tanstack/react-router'
import { TeamSettingsPage } from './team'

export const Route = createFileRoute('/settings/members')({
    component: TeamSettingsPage,
})
