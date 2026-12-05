import { createFileRoute } from '@tanstack/react-router'
import { NetworkTab } from '@/components/deployments/sandbox'

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId/network')({
  component: () => <div className="min-h-0 flex-1 overflow-auto"><NetworkTab /></div>,
})
