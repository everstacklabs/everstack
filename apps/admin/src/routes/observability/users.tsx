import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/observability/users')({
    component: RouteComponent,
})

function RouteComponent() {
    return <div>Hello "/observability/user"!</div>
}
