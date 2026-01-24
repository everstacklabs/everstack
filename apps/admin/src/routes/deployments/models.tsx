import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/deployments/models')({
    component: RouteComponent,
})

function RouteComponent() {
    return <div>Hello "/deployments/models"!</div>
}
