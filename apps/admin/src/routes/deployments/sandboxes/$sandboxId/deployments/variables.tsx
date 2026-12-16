import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { useHostingRedesign } from '@/lib/hosting-redesign'
import { deploymentSelection } from '@/components/deployments/sandbox/deployments/deployment-search'
import { DeploymentVariables } from '@/components/deployments/sandbox/deployments/deployment-variables'

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId/deployments/variables')({
  validateSearch: z.object({ database: z.string().optional().catch(undefined) }),
  component: VariablesRoute,
})

function VariablesRoute() {
  const { sandboxId } = Route.useParams()
  const { database } = deploymentSelection(Route.useSearch(), useHostingRedesign())
  const navigate = Route.useNavigate()
  const toList = () => void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments', params: { sandboxId } })
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <DeploymentVariables
        key={JSON.stringify([sandboxId, database])}
        sandboxId={sandboxId}
        databaseId={database}
        onNew={(databaseId) => void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments/new', params: { sandboxId }, search: { database: databaseId } })}
        onDone={(releaseId) => releaseId
          ? void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments/$releaseId', params: { sandboxId, releaseId } })
          : toList()}
        onCancel={toList}
      />
    </div>
  )
}
