import { createFileRoute } from '@tanstack/react-router'
import { CreateSandboxPage } from '@/components/deployments/sandbox/create-sandbox-page'

export const Route = createFileRoute('/deployments/sandboxes/new')({
    component: CreateSandboxPage,
})
