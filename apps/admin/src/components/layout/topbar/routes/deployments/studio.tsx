import { type ActionGroup } from '@/components/layout/topbar/types'

// The list draws its own controls (search, New workflow) in the tab row:
// see routes/deployments/studio/index.tsx.
export const DeploymentsStudioActions: ActionGroup[] = [
    {
        title: 'Studio',
        actions: [],
    },
]

export const DeploymentsStudioNewActions: ActionGroup[] = [
    {
        title: 'Studio',
        actions: [],
    },
]

// The editor (/studio/new, /studio/$workflowId) draws no topbar row: its
// name, link and actions live in the editor's own toolbar
// (components/deployments/studio/layout/studio-toolbar.tsx).
