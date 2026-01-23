import { type ActionGroup } from '@/components/layout/topbar/types'
import { Code } from '@everstack/ui/icons'

export const GatewayMcpGatewayActions: ActionGroup[] = [
    {
        title: 'MCP Gateway',
        actions: [
            {
                type: 'button',
                key: 'edit-gateway-mcp-gateway',
                label: 'Edit MCP Gateway',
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

