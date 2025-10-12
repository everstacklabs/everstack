import { useLocation } from '@tanstack/react-router'
import { useState, useCallback, useMemo } from 'react'
import { Plus, Download, Settings } from '@everstack/ui/icons'
import { CreateApiKeyDialog } from '@/components/keys'
import { type RouteActions, type TopbarAction } from './types'
import { SearchAction, FilterAction, ButtonAction, CustomAction } from './action-components'
import { getApiKeyTypeOptions } from '@/lib/api-key-utils'

// Define action configurations for different routes with smart grouping
const routeActions: RouteActions = {
    '/vault/api-keys': [
        {
            title: 'API Keys',
            actions: [
                // Search actions
                {
                    type: 'search',
                    key: 'search-keys',
                    label: 'Search',
                    searchParam: 'search',
                    placeholder: 'Search by name or hash...',
                    debounceMs: 300,
                },
                // Filter actions
                {
                    type: 'filter',
                    key: 'filter-type',
                    label: 'Type',
                    filterType: 'select',
                    storeKey: 'type',
                    storeAction: 'setType',
                    options: getApiKeyTypeOptions(),
                },
                {
                    type: 'filter',
                    key: 'filter-status',
                    label: 'Status',
                    filterType: 'select',
                    storeKey: 'status',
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
                    key: 'create-api-key',
                    label: 'Create New Key',
                    icon: Plus,
                    variant: 'default',
                    onClick: (setDialogOpen: (open: boolean) => void) => () => setDialogOpen(true),
                }
            ]
        }
    ],
    '/observability/events': [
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
    ],
    '/settings': [
        {
            title: 'Settings',
            actions: [
                {
                    type: 'button',
                    key: 'save-settings',
                    label: 'Save Settings',
                    icon: Settings,
                    variant: 'default',
                    className: 'bg-green-600 hover:bg-green-700 text-white',
                    onClick: () => () => {
                        // TODO: Implement save settings functionality
                        console.log('Save settings clicked')
                    },
                }
            ]
        }
    ]
}

export function TopbarActions() {
    const { pathname } = useLocation()
    const [isCreateDialogOpen, setIsCreateDialogOpen] = useState(false)

    // Get action groups for current route
    const currentGroups = useMemo(() =>
        routeActions[pathname as keyof typeof routeActions] || [],
        [pathname]
    )

    // Memoized render function for individual actions
    const renderAction = useCallback((action: TopbarAction) => {
        switch (action.type) {
            case 'search':
                return <SearchAction key={action.key} action={action} />
            case 'filter':
                return <FilterAction key={action.key} action={action} />
            case 'button':
                return (
                    <ButtonAction
                        key={action.key}
                        action={action}
                        onDialogOpen={setIsCreateDialogOpen}
                    />
                )
            case 'custom':
                return <CustomAction key={action.key} action={action} />
            default:
                return null
        }
    }, [setIsCreateDialogOpen])

    // Memoized render function for action groups
    const renderActionGroups = useMemo(() => {
        if (currentGroups.length === 0) return null

        return (
            <div className="flex items-center justify-between gap-4 pr-2 w-full">
                {/* Title and Search/Filters section */}
                <div className="flex items-center gap-4 flex-1">
                    {/* Page title */}
                    {currentGroups[0]?.title && (
                        <div className="flex items-center ml-2 text-lg font-semibold text-white">
                            {currentGroups[0].title}
                        </div>
                    )}

                    {/* Search and Filter actions */}
                    <div className="flex items-center gap-3">
                        {currentGroups.flatMap(group =>
                            group.actions.filter(action =>
                                action.type === 'search' || action.type === 'filter'
                            )
                        ).map(renderAction)}
                    </div>
                </div>

                {/* Button actions */}
                <div className="flex items-center gap-2">
                    {currentGroups.flatMap(group =>
                        group.actions.filter(action => action.type === 'button')
                    ).map(renderAction)}
                </div>
            </div>
        )
    }, [currentGroups, renderAction])

    return (
        <div className='flex items-center justify-between w-full'>
            {renderActionGroups}

            {/* Global dialogs */}
            {pathname === '/vault/api-keys' && (
                <CreateApiKeyDialog
                    open={isCreateDialogOpen}
                    onOpenChange={setIsCreateDialogOpen}
                />
            )}
        </div>
    )
}
