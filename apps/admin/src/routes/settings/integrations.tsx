import { useCallback } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { useLicenseStatus } from '@/hooks/license/use-license-status'
import { destinations } from '@/components/observability/alerts/destinations'
import { AlertsLive, AlertsPlan, AlertsSkeleton } from '@/components/settings/integrations/alerts-section'
import { CodeSection } from '@/components/settings/integrations/code-section'
import { parseInstallationId, useGitHubReturn } from '@/components/settings/integrations/github-connect'

// Settings > Integrations is two statements: where alerts go, and what
// Everstack can do with your code. This page is the home for alert
// destinations; Alerts keeps rules and history.

const searchSchema = z.object({
  // Opens Add destination: "new" for the kind picker, or a kind id ("slack").
  integration: z.string().optional().catch(undefined),
  // GitHub's return after an App install.
  installation_id: z.union([z.string(), z.number()]).optional().catch(undefined),
  setup_action: z.string().optional().catch(undefined),
})

export const Route = createFileRoute('/settings/integrations')({
  component: IntegrationsPage,
  validateSearch: searchSchema,
})

/** The destination kind a deep link names, 0 for the picker, undefined when closed. */
function addingKind(integration: string | undefined): number | undefined {
  if (!integration) return undefined
  return destinations.find((d) => d.id === integration)?.type ?? 0
}

function IntegrationsPage() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const gate = useFeatureGate(FeatureKey.ALERTS)
  const license = useLicenseStatus()

  const clearReturn = useCallback(
    () => void navigate({ search: (prev) => ({ ...prev, installation_id: undefined, setup_action: undefined }), replace: true }),
    [navigate],
  )
  const github = useGitHubReturn(parseInstallationId(search.installation_id), search.setup_action, clearReturn)

  // A GitHub link (?integration=github) has nothing to open; the section is on the page.
  const integration = search.integration === 'github' ? undefined : search.integration
  const setAdding = (kind: number | undefined) =>
    navigate({
      search: (prev) => ({
        ...prev,
        integration: kind === undefined ? undefined : kind === 0 ? 'new' : destinations.find((d) => d.type === kind)?.id ?? 'new',
      }),
      replace: true,
    })

  return (
    <div className="flex h-full w-full flex-col overflow-auto">
      {/* The license decides the gate; until it is read the gate would say blocked. */}
      {!license.data ? (
        <AlertsSkeleton />
      ) : gate.isBlocked ? (
        <AlertsPlan isCE={gate.isCE} upgradeUrl={gate.upgradeUrl} />
      ) : (
        <AlertsLive adding={addingKind(integration)} onAdding={setAdding} />
      )}
      <CodeSection returning={github.state} onRetryReturn={github.retry} />
    </div>
  )
}
