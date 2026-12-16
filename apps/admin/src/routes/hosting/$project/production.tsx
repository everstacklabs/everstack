import { createFileRoute } from '@tanstack/react-router'
import { ProductionPage } from '@/components/hosting/project-overview'
import { productionSearch } from '@/components/hosting/hosting-search'

export const Route = createFileRoute('/hosting/$project/production')({
  validateSearch: productionSearch,
  component: ProjectPage,
})

function ProjectPage() {
  const { project } = Route.useParams()
  return <ProductionPage slug={project} search={Route.useSearch()} />
}
