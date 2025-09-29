import { Navigate, createFileRoute } from "@tanstack/react-router"

export const Route = createFileRoute('/observability/')({
    component: () => <Navigate to="/observability/events" replace />,
})