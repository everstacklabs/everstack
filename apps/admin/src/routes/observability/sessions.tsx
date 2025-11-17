import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/observability/sessions')({
  component: RouteComponent,
})

function RouteComponent() {
  return <div>Hello "/observability/sessions"!</div>
}
