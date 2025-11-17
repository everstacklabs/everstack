import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/observability/alerts')({
  component: RouteComponent,
})

function RouteComponent() {
  return <div>Hello "/observability/alerts"!</div>
}
