import { createFileRoute } from '@tanstack/react-router'
import { MultiSessionDashboard } from '@/components/deployments/agents/multi-session-dashboard'

export const Route = createFileRoute('/deployments/agents/dashboard')({
    component: DashboardPage,
})

function DashboardPage() {
    return <MultiSessionDashboard />
}
