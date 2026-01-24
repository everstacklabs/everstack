import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/deployments/functions')({
  component: RouteComponent,
})

function RouteComponent() {
  return <div>Hello "/deployments/functions"!</div>
}
