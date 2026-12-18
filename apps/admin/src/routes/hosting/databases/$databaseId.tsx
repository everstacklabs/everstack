import { createFileRoute } from '@tanstack/react-router'
import { HostingDatabase } from '@/components/hosting/hosting-database'
import { databaseSearch } from '@/components/hosting/hosting-search'

export const Route = createFileRoute('/hosting/databases/$databaseId')({
  validateSearch: databaseSearch,
  component: DatabasePage,
})

function DatabasePage() {
  const { databaseId } = Route.useParams()
  const { tab } = Route.useSearch()
  return <HostingDatabase key={databaseId} databaseId={databaseId} tab={tab} />
}
