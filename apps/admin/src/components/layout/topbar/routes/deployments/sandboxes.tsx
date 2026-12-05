import { type ActionGroup } from '@/components/layout/topbar/types'
import { PrimaryAction } from '@/components/layout/shell/toolbar-controls'
import { Link, useNavigate } from '@tanstack/react-router'
import { Iconify } from '@everstack/ui/icons'
import { useQueryClient } from '@tanstack/react-query'
import { SANDBOX_INSTANCES_KEY } from '@/hooks/deployments/use-sandbox'

// Topbar actions for the sandboxes routes. All navigation/action
// buttons live here (not inside the page content), matching every
// other route in the app.

export const DeploymentsSandboxesNewActions: ActionGroup[] = [
    {
        title: (
            <span className="flex items-center gap-1.5">
                <Link
                    to="/deployments/sandboxes"
                    search={{ tab: 'instances' }}
                    className="text-sm font-normal text-brand-main-300 hover:text-white/80 light:hover:text-black/80 transition-colors"
                >
                    Sandboxes
                </Link>
                <span className="text-brand-main-400 text-sm">/</span>
                <span className="text-sm text-white light:text-brand-main-50 font-normal">New</span>
            </span>
        ),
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
                key: 'refresh-sandboxes',
                label: 'Refresh',
                component: RefreshSandboxesButton,
            },
            {
                type: 'custom',
                key: 'create-sandbox',
                requiredPermission: 'resource:create',
                label: 'Create Sandbox',
                component: CreateSandboxButton,
            },
        ],
    },
]

function RefreshSandboxesButton() {
    const queryClient = useQueryClient()
    return (
        <PrimaryAction
            label="Refresh"
            variant="outline"
            icon={<Iconify.Icon icon="heroicons:arrow-path" className="size-4" />}
            onClick={() => queryClient.invalidateQueries({ queryKey: SANDBOX_INSTANCES_KEY })}
        >
            <Iconify.Icon icon="heroicons:arrow-path" className="size-4" />
            Refresh
        </PrimaryAction>
    )
}

function CreateSandboxButton() {
    const navigate = useNavigate()
    return (
        <PrimaryAction label="Create Sandbox" onClick={() => navigate({ to: '/deployments/sandboxes/new' })} />
    )
}
