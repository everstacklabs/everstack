import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/vault/llm-providers/')({
    component: RouteComponent,
})

function RouteComponent() {
    return <div>Hello "/vault/llm-providers/"!</div>
}
