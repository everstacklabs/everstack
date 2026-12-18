import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { featureSearch } from '@/components/deployments-pages/scope'
import { ThingScopeRoute } from '@/components/deployments-pages/pages'

// One of the thing's slices grown to full size, under the same crumbs.
export const Route = createFileRoute('/deployments/projects_/$project/$env/services/$thing/$feature')({
  validateSearch: featureSearch.extend({ kind: z.enum(['app', 'worker', 'sandbox']).optional().catch(undefined) }),
  component: ThingFeature,
})

function ThingFeature() {
  const { project, env, thing, feature } = Route.useParams()
  const { kind } = Route.useSearch()
  return <ThingScopeRoute project={project} env={env} thing={thing} feature={feature} kind={kind} />
}
