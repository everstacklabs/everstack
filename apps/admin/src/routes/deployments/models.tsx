import { createFileRoute, Navigate } from '@tanstack/react-router'
import { useFeature } from '@/hooks/use-features'
import { FeatureKey } from '@/config/features'

export const Route = createFileRoute('/deployments/models')({
    component: RouteComponent,
})

function RouteComponent() {
    const hasModelManagement = useFeature(FeatureKey.MODEL_MANAGEMENT)

    if (!hasModelManagement) {
        return <Navigate to="/deployments/studio" />
    }

    return <div>Hello "/deployments/models"!</div>
}
