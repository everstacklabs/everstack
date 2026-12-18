import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { Button } from '@everstack/ui/components'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { DeploymentsList } from '@/components/deployments/sandbox/deployments/deployments-list'

// The list is the page. Search and the status the Filter menu narrowed it
// to live in the URL, so a filtered list can be linked and survives Back.
// The tab row's controls (search, filter) are drawn by the sandbox's route,
// which owns that row.
const deploymentsSearchSchema = z.object({
  q: z.string().optional().catch(undefined),
  show: z.enum(['ready', 'failed', 'in_progress', 'inactive']).optional().catch(undefined),
})

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId/deployments/')({
  validateSearch: deploymentsSearchSchema,
  component: DeploymentsRoute,
})

function DeploymentsRoute() {
  const { sandboxId } = Route.useParams()
  const { q = '', show } = Route.useSearch()
  const navigate = Route.useNavigate()
  const canEdit = usePermissions().can('resource:edit')
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <DeploymentsList
        sandboxId={sandboxId}
        query={q}
        show={show}
        onClear={() => void navigate({ search: (prev) => ({ ...prev, q: undefined, show: undefined }), replace: true })}
        onOpen={(release) => void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments/$releaseId', params: { sandboxId, releaseId: release.id } })}
        onVariables={canEdit ? () => void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments/variables', params: { sandboxId } }) : undefined}
        onRedeploy={canEdit ? (release) => void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments/new', params: { sandboxId }, search: { from: release.id } }) : undefined}
        onRollBack={canEdit ? (release) => void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments/new', params: { sandboxId }, search: { rollback: release.id } }) : undefined}
        newAction={
          canEdit ? (
            <Button onClick={() => void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments/new', params: { sandboxId } })}>New deployment</Button>
          ) : undefined
        }
      />
    </div>
  )
}
