import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { HostingOverview } from '@/components/hosting/hosting-overview'
import { ProjectList } from '@/components/hosting/project-list'
import { useProjectCapabilities } from '@/components/hosting/use-projects'
import { HostingSkeleton } from '@/components/hosting/hosting-skeleton'
import { Retry } from '@/components/hosting/detail-parts'
import { useMyAccess } from '@/hooks/auth/use-my-access'
import { getApiBaseUrl } from '@/lib/api-url'

export const Route = createFileRoute('/hosting/')({
  validateSearch: z.object({ page: z.coerce.number().int().positive().max(1_000_000).optional().catch(undefined) }),
  component: HostingPage,
})

function HostingPage() {
  const { page = 1 } = Route.useSearch()
  const navigate = Route.useNavigate()
  const access = useMyAccess()
  const canRead = access.isSuccess && !access.data.unavailable &&
    (!access.data.enforced || access.data.permissions.includes('sandboxes.read'))
  const caps = useProjectCapabilities(canRead)
  const onPage = (next: number) => void navigate({ search: { page: next ? next + 1 : undefined } })
  if (access.isPending || (canRead && caps.isPending)) return <div className="hosting-page"><HostingSkeleton /></div>
  if (canRead && caps.isError) return <div className="hosting-page"><Retry onRetry={caps.refetch}>Couldn’t check project access.</Retry></div>
  if (canRead && caps.isSuccess && caps.data.redesign && caps.data.enabled) return <ProjectList caps={caps.data} page={page - 1} onPage={onPage} />
  return <HostingOverview key={getApiBaseUrl()} page={page - 1} onPage={onPage} />
}
