import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/observability/reports')({
  component: RouteComponent,
})

function RouteComponent() {
  return <div>Hello "/observability/reports"!</div>
}
