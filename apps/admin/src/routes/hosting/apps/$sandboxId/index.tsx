import { createFileRoute } from '@tanstack/react-router'
import { HostingApp } from '@/components/hosting/hosting-app'
import { appSearch } from '@/components/hosting/hosting-search'

export const Route = createFileRoute('/hosting/apps/$sandboxId/')({
  validateSearch: appSearch,
  component: AppPage,
})

function AppPage() {
  const { sandboxId } = Route.useParams()
  const search = Route.useSearch()
  return <HostingApp key={sandboxId} sandboxId={sandboxId} search={search} />
}
