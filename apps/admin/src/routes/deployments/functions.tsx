import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { FunctionsPage } from '@/components/deployments/functions'

// The list is the page. Search lives in the URL, so a filtered list can be
// linked and survives Back; search and New function sit in the tab row.
const functionsSearchSchema = z.object({
  search: z.string().optional().catch(undefined),
})

export const Route = createFileRoute('/deployments/functions')({
  component: FunctionsRoute,
  validateSearch: functionsSearchSchema,
})

function FunctionsRoute() {
  const { search = '' } = Route.useSearch()
  const navigate = Route.useNavigate()
  const setSearch = (value: string) =>
    void navigate({ search: (prev) => ({ ...prev, search: value || undefined }), replace: true })
  return <FunctionsPage search={search} onSearch={setSearch} />
}
