import { type ActionGroup } from '@/components/layout/topbar/types'

// The page draws its own row (sections, Reset, Save config): see
// routes/gateway/config.tsx. Neither action carried a permission or feature
// gate here, so none is lost in the move.
export const GatewayConfigActions: ActionGroup[] = [
    {
        title: 'Configuration',
    },
]
