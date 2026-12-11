import { type ActionGroup } from '@/components/layout/topbar/types'

// The page draws its own controls (search, Add channel) in the tab row:
// see components/deployments/channels/channel-list.tsx.
export const DeploymentsChannelsActions: ActionGroup[] = [
    {
        title: 'Channels',
    },
]
