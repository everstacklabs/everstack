import { createFileRoute } from '@tanstack/react-router'
import { AutomationsView } from '@/components/deployments/sandbox/automations-view'

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId/automations')({
  component: () => <div className="flex min-h-0 flex-1 flex-col"><AutomationsView /></div>,
})
