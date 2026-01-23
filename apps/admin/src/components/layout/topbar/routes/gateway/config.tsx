import { type ActionGroup } from '@/components/layout/topbar/types'
import { Code } from '@everstack/ui/icons'

export const GatewayConfigActions: ActionGroup[] = [
    {
        title: 'Config',
        actions: [
            {
                type: 'button',
                key: 'edit-gateway-config',
                label: 'Edit Config',
                icon: Code,
                variant: 'default',
                onClick: () => () => {
                    // TODO: Implement edit profile functionality
                    console.log('Edit gateway config clicked')
                },
            }
        ]
    }
]

