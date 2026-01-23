import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/evaluations/datasets')({
  component: RouteComponent,
})

function RouteComponent() {
  return <div>Hello "/evaluations/datasets"!</div>
}
