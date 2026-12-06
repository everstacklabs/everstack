import { createFileRoute } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { CreateAnnotationQueuePage } from '@/components/evaluations/create-annotation-queue-page'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { DetailHeading } from '@/components/layout/shell/toolbar-controls'

export const Route = createFileRoute('/evaluations/annotation-queues_/new')({
  component: NewAnnotationQueueRoute,
})

function NewAnnotationQueueRoute() {
  const gate = useFeatureGate(FeatureKey.EVALUATIONS)

  if (gate.isBlocked) {
    return (
      <FeatureGateBanner
        featureName="Annotation Queues"
        description="Human review queues for data labeling and quality assurance."
        requiredTier="Pro"
        upgradeUrl={gate.upgradeUrl}
        isCE={gate.isCE}
      />
    )
  }

  return (
    <>
      {/* The page's one row: back to Queues. */}
      <PageToolbar>
        <div className="min-w-0 flex-1 basis-0">
          <DetailHeading backTo="/evaluations/annotation-queues" backLabel="Queues" title="New queue" />
        </div>
      </PageToolbar>
      <CreateAnnotationQueuePage />
    </>
  )
}
