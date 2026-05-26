import { Download } from '@everstacklabs/ui/icons'
import { type ActionGroup } from '@/components/layout/topbar/types'

export const ObservabilityOutcomesActions: ActionGroup[] = [
    {
        title: 'Outcomes',
        actions: [
            {
                type: 'button',
                key: 'export-outcomes',
                label: 'Export Outcomes',
                icon: Download,
                variant: 'outline',
                className: 'border-brand-main-600 text-white hover:bg-brand-main-800 hover:text-white',
                onClick: () => () => {
                    // TODO: Implement export functionality
                    console.log('Export outcomes clicked')
                },
            }
        ]
    }
]
