import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { ThingScopeRoute } from '@/components/deployments-pages/pages'

// One thing in a project's environment. `kind` is only a hint for which
// kind to resolve first; the server decides what the slug names.
export const Route = createFileRoute('/deployments/projects_/$project/$env/services/$thing/')({
  validateSearch: z.object({ kind: z.enum(['app', 'worker', 'sandbox']).optional().catch(undefined) }),
  component: Thing,
})

function Thing() {
  const { project, env, thing } = Route.useParams()
  const { kind } = Route.useSearch()
  return <ThingScopeRoute project={project} env={env} thing={thing} kind={kind} />
}
