import { createFileRoute, redirect } from '@tanstack/react-router'
import { SandboxSettingsPage } from '@/components/deployments/sandbox/settings-page'

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId/settings')({
  // Settings used to hold these sections; old links follow them to their tabs.
  beforeLoad: ({ location, params }) => {
    const hash = location.hash
    if (hash === 'logs') throw redirect({ to: '/deployments/sandboxes/$sandboxId/logs', params, replace: true })
    if (hash === 'ports') throw redirect({ to: '/deployments/sandboxes/$sandboxId/network', params, replace: true })
    if (hash === 'metrics' || hash === 'processes') throw redirect({ to: '/deployments/sandboxes/$sandboxId', params, replace: true })
  },
  component: SandboxSettingsPage,
})
