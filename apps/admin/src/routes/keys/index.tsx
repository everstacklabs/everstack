import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/keys/')({
    component: Keys,
})

function Keys() {
    return (
        <div>Keys start</div>
    )
}