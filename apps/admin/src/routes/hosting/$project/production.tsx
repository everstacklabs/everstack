import { createFileRoute } from '@tanstack/react-router'
import { ProductionPage } from '@/components/hosting/project-overview'

export const Route = createFileRoute('/hosting/$project/production')({
  component: ProjectPage,
})

function ProjectPage() {
  const { project } = Route.useParams()
  return <ProductionPage slug={project} />
}
