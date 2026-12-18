import { createFileRoute } from '@tanstack/react-router'
import { featureSearch } from '@/components/deployments-pages/scope'
import { ProjectScopeRoute } from '@/components/deployments-pages/pages'

// A shared feature grown to full size at one environment of a project.
export const Route = createFileRoute('/deployments/projects_/$project/$env/$feature')({
  validateSearch: featureSearch,
  component: EnvironmentFeature,
})

function EnvironmentFeature() {
  const { project, env, feature } = Route.useParams()
  return <ProjectScopeRoute project={project} env={env} feature={feature} />
}
