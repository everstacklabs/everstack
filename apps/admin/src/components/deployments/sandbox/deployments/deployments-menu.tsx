/**
 * The Deployments tab's rarer actions, behind its "..." menu: the
 * application's variables, custom domain, and Unpublish, which asks first.
 */
import { useState } from 'react'
import { CloudOff, Globe, Variable } from 'lucide-react'
import { toast } from '@everstack/ui/components'
import { OverflowMenu, type OverflowAction } from '@/components/layout/shell/toolbar-controls'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { ConsoleConfirm } from '../console-panel'
import { useDeploymentAction, useDeployments } from './use-deployments'

export function DeploymentsMenu({ sandboxId, onDomain, onVariables }: { sandboxId: string; onDomain: () => void; onVariables?: () => void }) {
  const { app } = useDeployments(sandboxId)
  const { can } = usePermissions()
  const [asking, setAsking] = useState(false)
  const unpublish = useDeploymentAction(sandboxId)
  if (!app) return null

  const actions: OverflowAction[] = []
  if (can('resource:edit') && onVariables) {
    actions.push({ key: 'variables', label: 'Variables', icon: <Variable aria-hidden />, onSelect: onVariables })
  }
  if (can('resource:edit') && app.published) {
    actions.push({ key: 'domain', label: 'Custom domain', icon: <Globe aria-hidden />, onSelect: onDomain })
  }
  // Unpublish also cancels a deployment that is queued or building.
  if (can('resource:delete') && (app.published || app.pending_release || app.active_release)) {
    actions.push({ key: 'unpublish', label: 'Unpublish', icon: <CloudOff aria-hidden />, onSelect: () => setAsking(true) })
  }
  return (
    <>
      <OverflowMenu label="More deployment actions" actions={actions} />
      <ConsoleConfirm
        open={asking}
        title="Unpublish this application?"
        description="Its public address stops answering, the custom domain is disconnected and a deployment in progress is cancelled. The sandboxes and their processes keep running, and running compute is still billed."
        confirmLabel="Unpublish"
        pending={unpublish.isPending}
        onCancel={() => setAsking(false)}
        onConfirm={() =>
          unpublish.mutate('unpublish', {
            onSuccess: () => {
              setAsking(false)
              toast.success('Application unpublished')
            },
            onError: (error) => {
              setAsking(false)
              toast.error(error.message)
            },
          })
        }
      />
    </>
  )
}
