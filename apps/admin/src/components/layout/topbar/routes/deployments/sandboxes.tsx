import { type ActionGroup } from '@/components/layout/topbar/types'

// Topbar actions for the sandboxes routes. All navigation/action
// buttons live here (not inside the page content), matching every
// other route in the app.

// The start page sits under the same Sandboxes tab and names itself in its
// own heading, so it draws no title band under the tabs.
export const DeploymentsSandboxesNewActions: ActionGroup[] = [{ actions: [] }]

// The list's own controls (search, Docs, New sandbox) sit in the tab row,
// drawn by the page (routes/deployments/sandboxes/index.tsx).
export const DeploymentsSandboxesActions: ActionGroup[] = [
    {
        title: 'Sandboxes',
        actions: [],
    },
]
