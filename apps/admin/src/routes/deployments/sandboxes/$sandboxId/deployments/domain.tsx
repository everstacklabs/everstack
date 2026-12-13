import { createFileRoute } from '@tanstack/react-router'
import { DeploymentDomain } from '@/components/deployments/sandbox/deployments/deployment-domain'

// The application's custom domain is a page of the Deployments tab.
export const Route = createFileRoute('/deployments/sandboxes/$sandboxId/deployments/domain')({
  component: DomainRoute,
})

function DomainRoute() {
  const { sandboxId } = Route.useParams()
  const navigate = Route.useNavigate()
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <DeploymentDomain sandboxId={sandboxId} onDone={() => void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments', params: { sandboxId } })} />
    </div>
  )
}
