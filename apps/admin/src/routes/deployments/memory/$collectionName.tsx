import { createFileRoute } from '@tanstack/react-router'
import { CollectionPage } from '@/components/deployments/memory/collection-page'

export const Route = createFileRoute('/deployments/memory/$collectionName')({
    component: CollectionDetailPage,
})

function CollectionDetailPage() {
    const { collectionName } = Route.useParams()
    return <CollectionPage key={collectionName} collectionName={collectionName} />
}
