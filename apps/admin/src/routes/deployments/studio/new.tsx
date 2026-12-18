import { createFileRoute } from '@tanstack/react-router'
import { useLayoutEffect, useState } from 'react'
import { StudioLayout } from '@/components/deployments/studio'
import { useStudioStore } from '@/stores/studio-store'

export const Route = createFileRoute('/deployments/studio/new')({
    component: NewWorkflowPage,
})

function NewWorkflowPage() {
    const reset = useStudioStore((s) => s.reset)

    const [ready, setReady] = useState(false)
    useLayoutEffect(() => {
        reset()
        setReady(true)
    }, [reset])

    return ready ? <StudioLayout /> : null
}
