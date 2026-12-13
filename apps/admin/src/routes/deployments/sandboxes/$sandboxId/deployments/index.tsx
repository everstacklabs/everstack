import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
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
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <DeploymentsList
        sandboxId={sandboxId}
        query={q}
        show={show}
        onClear={() => void navigate({ search: (prev) => ({ ...prev, q: undefined, show: undefined }), replace: true })}
      />
    </div>
  )
}
