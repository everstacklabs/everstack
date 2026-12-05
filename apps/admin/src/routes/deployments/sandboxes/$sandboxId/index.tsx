import { createFileRoute, redirect } from '@tanstack/react-router'

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId/')({
  beforeLoad: ({ params, search }) => {
    if (search.tab === undefined) return
    const { tab, files } = search
    if (['crons', 'webhooks'].includes(tab)) {
      throw redirect({ to: '/deployments/sandboxes/$sandboxId/automations', params, replace: true })
    }
    if (tab === 'events') {
      throw redirect({ to: '/deployments/sandboxes/$sandboxId/activity', params, hash: tab, replace: true })
    }
    if (['settings', 'recovery', 'ports', 'logs', 'metrics', 'processes'].includes(tab)) {
      throw redirect({ to: '/deployments/sandboxes/$sandboxId/settings', params, hash: tab === 'settings' ? '' : tab, replace: true })
    }
    throw redirect({ to: '/deployments/sandboxes/$sandboxId', params, search: { files: tab === 'files' ? files || '/workspace' : files }, replace: true })
  },
  component: () => null,
})
