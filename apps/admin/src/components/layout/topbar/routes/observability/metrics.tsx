import { Download } from '@everstack/ui/icons'
import { type ActionGroup } from '@/components/layout/topbar/types'

export const ObservabilityMetricsActions: ActionGroup[] = [
    {
        title: 'Metrics',
        actions: [
            {
                type: 'button',
                key: 'export-metrics',
                label: 'Export Metrics',
                icon: Download,
                variant: 'outline',
                className: 'border-brand-main-600 text-white hover:bg-brand-main-800 hover:text-white',
                onClick: () => () => {
                    // TODO: Implement export functionality
                    console.log('Export metrics clicked')
                },
            }
        ]
    }
]

