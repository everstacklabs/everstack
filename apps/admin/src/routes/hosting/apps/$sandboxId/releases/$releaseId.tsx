import { createFileRoute } from '@tanstack/react-router'
import { HostingApp } from '@/components/hosting/hosting-app'

export const Route = createFileRoute('/hosting/apps/$sandboxId/releases/$releaseId')({
  component: ReleasePage,
})

function ReleasePage() {
  const { sandboxId, releaseId } = Route.useParams()
  return <HostingApp key={JSON.stringify([sandboxId, releaseId])} sandboxId={sandboxId} releaseId={releaseId} />
}
