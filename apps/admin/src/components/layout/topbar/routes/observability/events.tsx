import { Download } from '@everstack/ui/icons'
import { type ActionGroup } from '@/components/layout/topbar/types'

export const observabilityEventsActions: ActionGroup[] = [
    {
        title: 'System Events',
        actions: [
            {
                type: 'button',
                key: 'export-events',
                label: 'Export Events',
                icon: Download,
                variant: 'outline',
                className: 'border-brand-main-600 text-white hover:bg-brand-main-800',
                onClick: () => () => {
                    // TODO: Implement export functionality
                    console.log('Export events clicked')
                },
            }
        ]
    }
]

