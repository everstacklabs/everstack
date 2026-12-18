import { createFileRoute } from '@tanstack/react-router'
import { UnplacedRoute } from '@/components/deployments-pages/pages'

// A slice of a thing in no project, grown to full size.
export const Route = createFileRoute('/deployments/unplaced/$kind/$id/$feature')({
  component: UnplacedFeature,
})

function UnplacedFeature() {
  const { kind, id, feature } = Route.useParams()
  return <UnplacedRoute kind={kind} id={id} feature={feature} />
}
