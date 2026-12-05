import { type ActionGroup } from '@/components/layout/topbar/types'
import { Link } from '@tanstack/react-router'

// Topbar actions for the sandboxes routes. All navigation/action
// buttons live here (not inside the page content), matching every
// other route in the app.

export const DeploymentsSandboxesNewActions: ActionGroup[] = [
    {
        title: (
            <span className="flex items-center gap-1.5">
                <Link
                    to="/deployments/sandboxes"
                    className="text-sm font-normal text-brand-main-300 transition-colors hover:text-brand-main-50"
                >
                    Sandboxes
                </Link>
                <span className="text-brand-main-400 text-sm">/</span>
                <span className="text-sm font-normal text-brand-main-50">New</span>
            </span>
        ),
        actions: [],
    },
]

// The list's own controls (search, Docs, New sandbox) sit in the tab row,
// drawn by the page (routes/deployments/sandboxes/index.tsx).
export const DeploymentsSandboxesActions: ActionGroup[] = [
    {
        title: 'Sandboxes',
        actions: [],
    },
]
