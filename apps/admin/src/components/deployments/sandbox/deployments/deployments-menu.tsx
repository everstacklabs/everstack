/**
 * The Deployments tab's rarer actions, behind its "..." menu: the
 * application's variables, custom domain, and Unpublish, which asks first.
 */
import { useHostingRedesign } from '@/lib/hosting-redesign'
import { useState } from 'react'
import { CloudOff, Globe, Variable } from 'lucide-react'
import { toast } from '@everstack/ui/components'
import { OverflowMenu, type OverflowAction } from '@/components/layout/shell/toolbar-controls'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { ConsoleConfirm } from '../console-panel'
import { isWorkerApp } from './release-model'
import { useDeploymentAction, useDeployments } from './use-deployments'

export function DeploymentsMenu({ sandboxId, onDomain, onVariables }: { sandboxId: string; onDomain: () => void; onVariables?: () => void }) {
  const { app } = useDeployments(sandboxId)
  const { can } = usePermissions()
  const redesign = useHostingRedesign()
  const [asking, setAsking] = useState(false)
  if (!app) return null

  const worker = redesign && isWorkerApp(app)
  const actions: OverflowAction[] = []
  if (can('resource:edit') && onVariables) {
    actions.push({ key: 'variables', label: 'Variables', icon: <Variable aria-hidden />, onSelect: onVariables })
  }
  if (can('resource:edit') && app.published && !worker) {
    actions.push({ key: 'domain', label: 'Custom domain', icon: <Globe aria-hidden />, onSelect: onDomain })
  }
  // Unpublish also cancels a deployment that is queued or building.
  if (can('resource:delete') && (app.published || app.pending_release || app.active_release)) {
    actions.push({ key: 'unpublish', label: worker ? 'Deactivate worker' : 'Unpublish', icon: <CloudOff aria-hidden />, onSelect: () => setAsking(true) })
  }
  return (
    <>
      <OverflowMenu label="More deployment actions" actions={actions} />
      <UnpublishConfirmation sandboxId={sandboxId} worker={worker} open={asking} onClose={() => setAsking(false)} />
    </>
  )
}

export function UnpublishConfirmation({ sandboxId, worker, open, onClose }: {
  sandboxId: string; worker: boolean; open: boolean; onClose: () => void
}) {
  const unpublish = useDeploymentAction(sandboxId)
  return (
    <ConsoleConfirm
      open={open}
      title={worker ? 'Deactivate this worker?' : 'Unpublish this application?'}
      description={worker
        ? 'The active worker release is retired and any pending deployment is cancelled. The sandbox stays running and running compute is still billed.'
        : 'Its public address stops answering, the custom domain is disconnected and a deployment in progress is cancelled. The sandboxes and their processes keep running, and running compute is still billed.'}
      confirmLabel={worker ? 'Deactivate worker' : 'Unpublish'}
      pending={unpublish.isPending}
      onCancel={onClose}
      onConfirm={() =>
        unpublish.mutate('unpublish', {
          onSuccess: () => {
            onClose()
            toast.success(worker ? 'Worker deactivated' : 'Application unpublished')
          },
          onError: (error) => {
            onClose()
            toast.error(error.message)
          },
        })
      }
    />
  )
}
