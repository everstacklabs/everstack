import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { useHostingRedesign } from '@/lib/hosting-redesign'
import { deploymentSelection } from '@/components/deployments/sandbox/deployments/deployment-search'
import { DeploymentNew } from '@/components/deployments/sandbox/deployments/deployment-new'

// New deployment is a page. `from` redeploys an earlier deployment (its
// source and settings filled in); `rollback` rebuilds a release's commit.
const newDeploymentSearchSchema = z.object({
  from: z.string().optional().catch(undefined),
  rollback: z.string().optional().catch(undefined),
  worker: z.union([z.string(), z.boolean()]).optional().catch(undefined),
  database: z.string().optional().catch(undefined),
})

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId/deployments/new')({
  validateSearch: newDeploymentSearchSchema,
  component: NewDeploymentRoute,
})

function NewDeploymentRoute() {
  const { sandboxId } = Route.useParams()
  const search = Route.useSearch()
  const { from, rollback } = search
  const { worker, database } = deploymentSelection(search, useHostingRedesign())
  const navigate = Route.useNavigate()
  const toList = () => void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments', params: { sandboxId } })
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <DeploymentNew
        key={JSON.stringify([sandboxId, from, rollback, worker, database])}
        sandboxId={sandboxId}
        fromId={from}
        rollbackId={rollback}
        worker={worker}
        databaseId={database}
        // Straight to the new deployment's page, to watch it build.
        onDone={(releaseId) =>
          releaseId
            ? void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments/$releaseId', params: { sandboxId, releaseId } })
            : toList()
        }
        onCancel={toList}
      />
    </div>
  )
}
