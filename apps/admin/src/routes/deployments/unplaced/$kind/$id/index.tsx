import { createFileRoute } from '@tanstack/react-router'
import { UnplacedRoute } from '@/components/deployments-pages/pages'

// A thing in no project: its own page, "Not in a project".
export const Route = createFileRoute('/deployments/unplaced/$kind/$id/')({
  component: Unplaced,
})

function Unplaced() {
  const { kind, id } = Route.useParams()
  return <UnplacedRoute kind={kind} id={id} />
}
