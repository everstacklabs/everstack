import { createFileRoute } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { CreateEvalRunPage } from '@/components/evaluations/create-eval-run-page'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { DetailHeading } from '@/components/layout/shell/toolbar-controls'

export const Route = createFileRoute('/evaluations/runs_/new')({
  component: NewEvalRunRoute,
})

function NewEvalRunRoute() {
  const gate = useFeatureGate(FeatureKey.EVALUATIONS)

  if (gate.isBlocked) {
    return (
      <FeatureGateBanner
        featureName="Evaluation Runs"
        description="Run evaluations with scheduled runs, regression detection, and scoring."
        requiredTier="Pro"
        upgradeUrl={gate.upgradeUrl}
        isCE={gate.isCE}
      />
    )
  }

  return (
    <>
      {/* The page's one row: back to Runs. */}
      <PageToolbar>
        <div className="min-w-0 flex-1 basis-0">
          <DetailHeading backTo="/evaluations/runs" backLabel="Runs" title="New run" />
        </div>
      </PageToolbar>
      <CreateEvalRunPage />
    </>
  )
}
