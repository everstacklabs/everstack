import { type ActionGroup } from '@/components/layout/topbar/types'

// The page draws its own row (views, Add storage config) and keeps the
// create permission there: see routes/storage/overview.tsx.
export const StorageActions: ActionGroup[] = [
    {
        title: 'Storage',
    },
]
