import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/gateway/config')({
  component: RouteComponent,
})

function RouteComponent() {
  return <div>Hello "/gateway/config"!</div>
}
