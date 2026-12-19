import { createFileRoute } from '@tanstack/react-router'
import { ProjectScopeRoute } from '@/components/deployments-pages/pages'

// One project in one environment. Without the deployments_pages capability
// the path does not exist, as on master.
export const Route = createFileRoute('/deployments/projects_/$project/$env/')({
  component: ProjectEnvironment,
})

function ProjectEnvironment() {
  const { project, env } = Route.useParams()
  return <ProjectScopeRoute project={project} env={env} />
}
