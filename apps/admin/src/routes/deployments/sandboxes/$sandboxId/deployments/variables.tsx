import { createFileRoute, useLocation } from '@tanstack/react-router'
import { DeploymentVariables } from '@/components/deployments/sandbox/deployments/deployment-variables'

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId/deployments/variables')({
  component: VariablesRoute,
})

function VariablesRoute() {
  const { sandboxId } = Route.useParams()
  const navigate = Route.useNavigate()
  const hash = useLocation({ select: (location) => location.hash })
  const linkDatabase = /^link-database-([a-z0-9_-]+)$/i.exec(hash)?.[1]
  const toList = () => void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments', params: { sandboxId } })
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <DeploymentVariables
        sandboxId={sandboxId}
        linkDatabase={linkDatabase}
        onNew={() => void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments/new', params: { sandboxId } })}
        onDone={(releaseId) => releaseId
          ? void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments/$releaseId', params: { sandboxId, releaseId } })
          : toList()}
        onCancel={toList}
      />
    </div>
  )
}
