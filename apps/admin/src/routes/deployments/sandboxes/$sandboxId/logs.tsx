import { createFileRoute } from '@tanstack/react-router'
import { LogsTab } from '@/components/deployments/sandbox/logs-tab'

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId/logs')({
  component: () => <div className="flex min-h-0 flex-1 flex-col"><LogsTab /></div>,
})
