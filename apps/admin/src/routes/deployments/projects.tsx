import { createFileRoute, DefaultGlobalNotFound } from '@tanstack/react-router'
import { z } from 'zod'
import { ProjectList } from '@/components/hosting/project-list'
import { Undecided } from '@/components/deployments-live/undecided'
import { useProjectCapabilities } from '@/components/hosting/use-projects'
import { HostingSkeleton } from '@/components/hosting/hosting-skeleton'
import { Retry } from '@/components/hosting/detail-parts'
import { useMyAccess } from '@/hooks/auth/use-my-access'
import { useDeploymentsAwaited } from '@/hooks/use-deployments-awaited'
import { useDeploymentsNav, useDeploymentsSettled } from '@/lib/hosting-redesign'

export const Route = createFileRoute('/deployments/projects')({
  validateSearch: z.object({ page: z.coerce.number().int().positive().max(1_000_000).optional().catch(undefined) }),
  component: DeploymentsProjects,
})

// Today's project list under Deployments. Without the capability the page
// does not exist, as before; a person known to have it is told it is waiting.
function DeploymentsProjects() {
  const on = useDeploymentsNav()
  const settled = useDeploymentsSettled()
  const awaited = useDeploymentsAwaited()
  const { page = 1 } = Route.useSearch()
  const navigate = Route.useNavigate()
  const access = useMyAccess()
  const canRead = access.isSuccess && !access.data.unavailable &&
    (!access.data.enforced || access.data.permissions.includes('sandboxes.read'))
  const caps = useProjectCapabilities(on && canRead)
  const onPage = (next: number) => void navigate({ search: { page: next ? next + 1 : undefined } })
  if (!on && awaited) return <Undecided />
  if (!on) return settled ? <DefaultGlobalNotFound /> : <div className="hosting-page"><HostingSkeleton /></div>
  if (access.isPending || (canRead && caps.isPending)) return <div className="hosting-page"><HostingSkeleton /></div>
  if (canRead && caps.isLoadingError) return <div className="hosting-page"><Retry onRetry={caps.refetch}>Couldn’t check project access.</Retry></div>
  if (canRead && caps.data?.redesign && caps.data.enabled) return <ProjectList caps={caps.data} page={page - 1} onPage={onPage} />
  return <DefaultGlobalNotFound />
}
