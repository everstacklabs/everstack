import { type ActionGroup } from '@/components/layout/topbar/types'

// The page draws its own controls (search, New function) in the tab row:
// see routes/deployments/functions.tsx.
export const DeploymentsFunctionsActions: ActionGroup[] = [
    {
        title: 'Functions',
    },
]
