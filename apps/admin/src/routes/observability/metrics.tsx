import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/observability/metrics')({
  component: RouteComponent,
})

function RouteComponent() {
  return <div>Hello "/observability/metrics"!</div>
}
