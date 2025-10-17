import { Download } from '@everstack/ui/icons'
import { type ActionGroup } from '@/components/layout/topbar/types'

export const observabilityLogsActions: ActionGroup[] = [
    {
        title: 'Logs',
        actions: [
            {
                type: 'button',
                key: 'export-logs',
                label: 'Export Logs',
                icon: Download,
                variant: 'outline',
                className: 'border-brand-main-600 text-white hover:bg-brand-main-800',
                onClick: () => () => {
                    // TODO: Implement export functionality
                    console.log('Export logs clicked')
                },
            }
        ]
    }
]

