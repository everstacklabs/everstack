import { createFileRoute } from '@tanstack/react-router'
import { NetworkView } from '@/components/deployments/sandbox/network-view'

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId/network')({
  component: () => <div className="flex min-h-0 flex-1 flex-col"><NetworkView /></div>,
})
