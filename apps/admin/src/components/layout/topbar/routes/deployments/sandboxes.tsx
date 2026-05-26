import { type ActionGroup } from '@/components/layout/topbar/types'
import { useNavigate } from '@tanstack/react-router'
import { Button } from '@everstacklabs/ui/components'

export const DeploymentsSandboxesNewActions: ActionGroup[] = [
    {
        title: 'Sandboxes',
        actions: [],
    },
]

export const DeploymentsSandboxesActions: ActionGroup[] = [
    {
        title: 'Sandboxes',
        actions: [],
    },
    {
        actions: [
            {
                type: 'custom',
                key: 'create-sandbox',
                label: 'Create Sandbox',
                component: CreateSandboxButton,
            },
        ],
    },
]

function CreateSandboxButton() {
    const navigate = useNavigate()
    return (
        <Button
            variant="default"
            size="default"
            onClick={() => navigate({ to: '/deployments/sandboxes/new' })}
        >
            Create Sandbox
        </Button>
    )
}