import { createFileRoute } from '@tanstack/react-router'
import { DeploymentDetail } from '@/components/deployments/sandbox/deployments/deployment-detail'

// One deployment's page: its build steps, release settings and health.
export const Route = createFileRoute('/deployments/sandboxes/$sandboxId/deployments/$releaseId')({
  component: DeploymentRoute,
})

function DeploymentRoute() {
  const { sandboxId, releaseId } = Route.useParams()
  const navigate = Route.useNavigate()
  const toNew = (search: { from?: string; rollback?: string }) =>
    void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments/new', params: { sandboxId }, search })
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <DeploymentDetail
        key={releaseId}
        sandboxId={sandboxId}
        releaseId={releaseId}
        onBack={() => void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments', params: { sandboxId } })}
        onRedeploy={(release) => toNew({ from: release.id })}
        onRollBack={(release) => toNew({ rollback: release.id })}
      />
    </div>
  )
}
