import { createFileRoute } from '@tanstack/react-router'
import { ProjectUsagePage } from '@/components/hosting/project-usage'
import { usageSearch } from '@/server/hosting-usage'

export const Route = createFileRoute('/hosting/$project/usage')({
  validateSearch: usageSearch,
  component: UsagePage,
})

function UsagePage() {
  const { project } = Route.useParams()
  const navigate = Route.useNavigate()
  return <ProjectUsagePage slug={project} search={Route.useSearch()}
    onChange={(search) => void navigate({ search, resetScroll: false })} />
}
