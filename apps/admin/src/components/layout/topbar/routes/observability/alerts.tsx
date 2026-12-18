import { type ActionGroup } from '@/components/layout/topbar/types'

// The page draws its own row (views, filter, Create alert rule or New
// destination): see routes/observability/alerts.tsx.
export const ObservabilityAlertsActions: ActionGroup[] = [
    {
        title: 'Alerts',
    },
]
