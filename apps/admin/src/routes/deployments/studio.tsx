import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/deployments/studio')({
  component: RouteComponent,
})

function RouteComponent() {
  return <div>Hello "/deployments/studio"!</div>
}
