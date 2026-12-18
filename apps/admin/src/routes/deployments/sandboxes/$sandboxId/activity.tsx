import { createFileRoute } from '@tanstack/react-router'
import { ActivityView } from '@/components/deployments/sandbox/activity-view'

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId/activity')({
  component: () => <div className="flex min-h-0 flex-1 flex-col"><ActivityView /></div>,
})
