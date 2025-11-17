import { Iconify } from '@everstack/ui/icons'
import { type ActionGroup } from '@/components/layout/topbar/types'

export const VaultLlmProvidersActions: ActionGroup[] = [
    {
        title: 'LLM Providers',
        actions: [
            // Search actions
            {
                type: 'search',
                key: 'search-llm-providers',
                label: 'Search',
                searchParam: 'search',
                placeholder: 'OpenAI, Anthropic, etc...',
                debounceMs: 300,
            },
            // Filter actions
            {
                type: 'filter',
                key: 'filter-llm-provider-type',
                label: 'Type',
                filterType: 'select',
                storeKey: 'llm-provider-type',
                storeAction: 'setType',
                options: [
                    { value: 'all', label: 'All Types' },
                    { value: 'openai', label: 'OpenAI' },
                    { value: 'anthropic', label: 'Anthropic' },
                ]
            },
            {
                type: 'filter',
                key: 'filter-llm-provider-status',
                label: 'Status',
                filterType: 'select',
                storeKey: 'llm-provider-status',
                storeAction: 'setStatus',
                options: [
                    { value: 'all', label: 'All Status' },
                    { value: 'active', label: 'Active' },
                    { value: 'expired', label: 'Expired' },
                ],
            },
        ]
    },
    {
        actions: [
            // Button actions
            {
                type: 'button',
                key: 'create-llm-provider-keys',
                label: 'Add Custom Provider',
                icon: <Iconify.Icon icon="ri:apps-2-ai-line" className="w-6 h-6" />,
                variant: 'default',
                onClick: (setDialogOpen: (open: boolean) => void) => () => setDialogOpen(true),
            }
        ]
    }
]

