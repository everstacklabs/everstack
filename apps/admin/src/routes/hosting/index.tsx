import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { HostingOverview } from '@/components/hosting/hosting-overview'
import { getApiBaseUrl } from '@/lib/api-url'

export const Route = createFileRoute('/hosting/')({
  validateSearch: z.object({ page: z.coerce.number().int().positive().max(1_000_000).optional().catch(undefined) }),
  component: HostingPage,
})

function HostingPage() {
  const { page = 1 } = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <HostingOverview
      key={getApiBaseUrl()}
      page={page - 1}
      onPage={(next) => void navigate({ search: { page: next ? next + 1 : undefined } })}
    />
  )
}
