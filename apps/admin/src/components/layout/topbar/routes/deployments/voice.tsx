import { type ActionGroup } from '@/components/layout/topbar/types'

// The page draws its own controls (search, New voice profile) in the tab
// row: see components/deployments/voice/voice-profiles-list.tsx.
export const DeploymentsVoiceActions: ActionGroup[] = [
    {
        title: 'Voice Profiles',
    },
]
