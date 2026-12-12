import { createFileRoute } from '@tanstack/react-router'
import { useMemo, useState } from 'react'
import { z } from 'zod'
import { useConfiguredProviders, useToggleProvider, useDeleteProvider, useSyncStatus, useReloadConfig, providerKeys } from '@/hooks/vault/use-providers'
import { ConfigureProviderSheet, ProvidersTable } from '@/components/providers'
import { catalogMatches } from '@/components/providers/catalog-search'
import { CatalogUpdateBanner } from '@/components/catalog'
import { CatalogSyncSettings } from '@/components/catalog/catalog-sync-settings'
import { Iconify } from '@everstack/ui/icons'
import { Button } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { SkelRows } from '@everstack/ui/rows'
import { toast } from '@everstack/ui/components'
import { configureProvider, getProvider } from '@/server/providers'
import { useQueryClient } from '@tanstack/react-query'
import { isCloudManaged } from '@/lib/cloud-mode'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageViews } from '@/components/layout/shell/page-views'
import {
    FilterChips,
    FilterMenu,
    OverflowMenu,
    ToolbarSearch,
    type FilterDimension,
} from '@/components/layout/shell/toolbar-controls'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'

const { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter } = ui

const PROVIDER_TABS = ['configured', 'available'] as const
type ProviderTab = (typeof PROVIDER_TABS)[number]

const providersSearchSchema = z.object({
    tab: z.enum(PROVIDER_TABS).optional().catch(undefined),
    search: z.string().optional().catch(undefined),
    status: z.enum(['enabled', 'disabled']).optional().catch(undefined),
})

/** Only the view is remembered; a search or a filter is a one-off. */
const MEMORY_KEYS = ['tab'] as const

export const Route = createFileRoute('/vault/llm-providers/')({
    component: LLMProvidersPage,
    validateSearch: providersSearchSchema,
    beforeLoad: restorePageMemory('llm-providers', MEMORY_KEYS, (s) => providersSearchSchema.safeParse(s).success),
})

function LLMProvidersPage() {
    const search = Route.useSearch()
    const navigate = Route.useNavigate()
    useRememberPage('llm-providers', { tab: search.tab }, MEMORY_KEYS)
    const { data, isLoading, error } = useConfiguredProviders()
    const [cloudManaged] = useState(isCloudManaged)
    const providers = data?.providers || []
    const [configureDialogOpen, setConfigureDialogOpen] = useState(false)
    const [selectedProviderName, setSelectedProviderName] = useState<string | null>(null)
    const [deleteConfirmProvider, setDeleteConfirmProvider] = useState<string | null>(null)
    const [syncSettingsOpen, setSyncSettingsOpen] = useState(false)
    const deleteProviderMutation = useDeleteProvider()
    const toggleProviderMutation = useToggleProvider()
    const queryClient = useQueryClient()

    const handleConfigure = (providerName: string) => {
        setSelectedProviderName(providerName)
        setConfigureDialogOpen(true)
    }

    const handleToggle = async (providerName: string, isActive: boolean) => {
        const provider = providers.find(p => p.catalog?.name === providerName)
        if (!provider) return

        try {
            await toggleProviderMutation.mutateAsync({ providerName, isActive })
            toast.success(`${provider.catalog?.displayName || providerName} ${isActive ? 'enabled' : 'disabled'}`)
        } catch (error) {
            toast.error(`Failed to toggle provider: ${error instanceof Error ? error.message : 'Unknown error'}`)
        }
    }

    const handleToggleDefault = async (providerName: string, setAsDefault: boolean) => {
        try {
            // Get current provider config
            const providerResponse = await getProvider(providerName)
            const provider = providerResponse.provider
            const config = provider?.configuration

            if (!config) {
                toast.error('Provider not configured')
                return
            }

            // Prevent setting inactive provider as default
            if (setAsDefault && !provider.isActive) {
                toast.error('Cannot set inactive provider as default. Please enable the provider first.')
                return
            }

            // If trying to remove default and this is the only provider, prevent it
            if (!setAsDefault) {
                const configuredProviders = providers.filter(p => p.isConfigured)
                if (configuredProviders.length === 1) {
                    toast.error('Cannot remove default status from the only configured provider')
                    return
                }
            }

            // Update custom settings
            const customSettings = { ...(config.customSettings || {}) }
            if (setAsDefault) {
                customSettings.default = 'true'
            } else {
                delete customSettings.default
            }

            // Update provider configuration
            await configureProvider({
                providerName,
                apiKey: undefined, // Keep existing
                enabledModels: config.enabledModels || [],
                customBaseUrl: config.customBaseUrl || undefined,
                customSettings,
            })

            // Refresh providers list
            queryClient.invalidateQueries({ queryKey: providerKeys.all })

            toast.success(setAsDefault
                ? `${providerName} set as default provider`
                : `${providerName} removed as default provider`
            )
        } catch (error) {
            toast.error(`Failed to update default provider: ${error instanceof Error ? error.message : 'Unknown error'}`)
        }
    }

    const handleDelete = async (providerName: string) => {
        const provider = providers.find(p => p.catalog?.name === providerName)

        if (!provider) return

        try {
            await deleteProviderMutation.mutateAsync(providerName)
            toast.success(`${provider.catalog?.displayName || providerName} configuration deleted`)
            setDeleteConfirmProvider(null)
        } catch (error) {
            toast.error(`Failed to delete: ${error instanceof Error ? error.message : 'Unknown error'}`)
        }
    }

    // Separate providers into configured and unconfigured, sorted alphabetically
    const byName = (a: (typeof providers)[number], b: (typeof providers)[number]) =>
        (a.catalog?.displayName || '').localeCompare(b.catalog?.displayName || '')
    const configuredProviders = providers.filter(p => p.isConfigured).sort(byName)
    const unconfiguredProviders = providers.filter(p => !p.isConfigured).sort(byName)

    // With no view chosen, open where there is something: configured
    // providers once there are any, the catalog before that.
    const tab: ProviderTab = search.tab ?? (configuredProviders.length > 0 || isLoading ? 'configured' : 'available')
    const update = (patch: Partial<z.infer<typeof providersSearchSchema>>) =>
        navigate({ search: (prev) => ({ ...prev, ...patch }), replace: true })

    const inView = tab === 'configured' ? configuredProviders : unconfiguredProviders
    const query = (search.search ?? '').trim().toLowerCase()
    const selectedCatalog = inView.find((provider) => provider.catalog?.name === selectedProviderName)?.catalog
    const shown = useMemo(
        () =>
            inView.filter((p) => {
                if (tab === 'configured' && search.status && (search.status === 'enabled') !== p.isActive) return false
                if (!query) return true
                return [p.catalog?.displayName, p.catalog?.name].some((v) => v?.toLowerCase().includes(query))
                    || catalogMatches(p.catalog?.models, query).length > 0
            }),
        [inView, tab, search.status, query],
    )

    // Only configured providers can be on or off.
    const filters: FilterDimension[] =
        tab === 'configured' && configuredProviders.length > 0
            ? [{
                  key: 'status',
                  label: 'Status',
                  value: search.status,
                  options: [
                      { value: 'enabled', label: 'Enabled', count: configuredProviders.filter(p => p.isActive).length },
                      { value: 'disabled', label: 'Disabled', count: configuredProviders.filter(p => !p.isActive).length },
                  ],
                  onChange: (status) => update({ status: status as 'enabled' | 'disabled' | undefined }),
              }]
            : []

    return (
        <div className='flex w-full flex-col'>
            <PageToolbar>
                <PageViews<ProviderTab>
                    label='Provider views'
                    value={tab}
                    // A search and a filter belong to the list they narrowed.
                    onChange={(value) => navigate({ search: { tab: value }, replace: true })}
                    tabs={[
                        { key: 'configured', label: 'Configured', count: data ? configuredProviders.length : undefined },
                        { key: 'available', label: 'Available', count: data ? unconfiguredProviders.length : undefined },
                    ]}
                />
                <span className='ml-auto' />
                {(inView.length > 0 || !!search.search) && (
                    <ToolbarSearch
                        label='Search providers and models'
                        placeholder='Provider or model…'
                        value={search.search ?? ''}
                        onChange={(q) => update({ search: q || undefined })}
                        className='max-md:w-28'
                    />
                )}
                <FilterMenu dimensions={filters} />
                <OverflowMenu
                    actions={[
                        {
                            key: 'catalog-sync',
                            label: 'Catalog sync',
                            icon: <Iconify.Icon icon='ri:refresh-line' />,
                            onSelect: () => setSyncSettingsOpen(true),
                        },
                    ]}
                />
            </PageToolbar>
            <CatalogSyncSettings open={syncSettingsOpen} onOpenChange={setSyncSettingsOpen} />
            <FilterChips dimensions={filters} className='shrink-0 px-4 py-1.5 es-rule-b' />

            {isLoading && (
                <SkelRows count={8} label='Loading providers' lead='tile' lines={2} meta trail='icon' flush className='es-rule-b' />
            )}

            {error && (
                <ListEmpty icon='lucide:triangle-alert' title='Could not load providers'>
                    {error.message}
                </ListEmpty>
            )}

            {!isLoading && !error && (
                <>
                    <CatalogUpdateBanner />
                    {!cloudManaged && <SelfHostedConfigSyncNotice />}

                    {providers.length === 0 ? (
                        <ListEmpty icon='hugeicons:ai-cloud-01' title='No providers available'>
                            No LLM providers were found in the catalog.
                        </ListEmpty>
                    ) : inView.length === 0 ? (
                        tab === 'configured' ? (
                            <ListEmpty
                                icon='hugeicons:ai-cloud-01'
                                title='No providers configured'
                                action={
                                    <Button variant='outline' onClick={() => navigate({ search: { tab: 'available' }, replace: true })}>
                                        Browse providers
                                    </Button>
                                }
                            >
                                Add an API key for a provider to route requests to its models through the gateway.
                            </ListEmpty>
                        ) : (
                            <ListEmpty icon='lucide:circle-check' title='Every provider is configured'>
                                Each provider in the catalog has a configuration.
                            </ListEmpty>
                        )
                    ) : shown.length === 0 ? (
                        <ListEmpty
                            icon='lucide:search'
                            title='No providers match'
                            action={
                                <Button variant='outline' onClick={() => update({ search: undefined, status: undefined })}>
                                    Clear search and filters
                                </Button>
                            }
                        />
                    ) : (
                        <ProvidersTable
                            providers={shown}
                            query={query}
                            onConfigure={handleConfigure}
                            onToggle={handleToggle}
                            onDelete={(name: string) => setDeleteConfirmProvider(name)}
                            onToggleDefault={handleToggleDefault}
                            isConfiguredTable={tab === 'configured'}
                        />
                    )}
                </>
            )}

            {/* Configure Provider Sheet */}
            <ConfigureProviderSheet
                open={configureDialogOpen}
                onOpenChange={(open) => {
                    setConfigureDialogOpen(open)
                    if (!open) setSelectedProviderName(null)
                }}
                providerName={selectedProviderName}
                initialModelSearch={
                    query && ![selectedCatalog?.displayName, selectedCatalog?.name].some((v) => v?.toLowerCase().includes(query))
                        ? query
                        : ''
                }
            />

            {/* Delete Confirmation Dialog */}
            <Dialog open={!!deleteConfirmProvider} onOpenChange={(open) => !open && setDeleteConfirmProvider(null)}>
                <DialogContent className="bg-brand-main-800 border-brand-main-500">
                    <DialogHeader className='flex flex-col gap-2 space-y-4'>
                        <DialogTitle className="text-brand-main-50 text-left">Delete Provider Configuration</DialogTitle>
                        <DialogDescription className="text-brand-main-300 text-left">
                            Are you sure you want to delete the configuration for{' '}
                            <span className="font-semibold text-brand-main-50">
                                {providers.find(p => p.catalog?.name === deleteConfirmProvider)?.catalog?.displayName}
                            </span>
                            ? This will remove the API key and all model configurations.
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button
                            variant="ghost"
                            onClick={() => setDeleteConfirmProvider(null)}
                            className="text-brand-main-50 hover:bg-brand-main-700"
                        >
                            Cancel
                        </Button>
                        <Button
                            variant="destructive"
                            onClick={() => deleteConfirmProvider && handleDelete(deleteConfirmProvider)}
                            disabled={deleteProviderMutation.isPending}
                        >
                            {deleteProviderMutation.isPending ? (
                                <>
                                    <Iconify.Icon icon="heroicons:arrow-path" className="size-4 animate-spin" />
                                    Deleting...
                                </>
                            ) : (
                                <>
                                    <Iconify.Icon icon="heroicons:trash" className="size-4" />
                                    Delete
                                </>
                            )}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    )
}

function SelfHostedConfigSyncNotice() {
    const { data: syncStatus } = useSyncStatus()
    const reloadMutation = useReloadConfig()

    if (!syncStatus || syncStatus.inSync) {
        return null
    }

    return (
        <div className='flex items-center justify-between gap-3 border border-warning-border bg-warning-surface px-3 py-2 text-xs text-warning'>
            <div className='flex min-w-0 items-center gap-2.5'>
                <span className='flex size-6 shrink-0 items-center justify-center rounded-sm bg-warning-surface text-warning'>
                    <Iconify.Icon icon='mdi:file-refresh-outline' className='h-4 w-4' />
                </span>
                <div className='min-w-0'>
                    <p className='font-medium text-warning'>Provider config file changed</p>
                    <p className='mt-0.5 truncate text-warning'>
                        Reload to apply the latest YAML provider settings to the database.
                    </p>
                </div>
            </div>
            <button
                onClick={async () => {
                    try {
                        await reloadMutation.mutateAsync()
                        toast.success('Config reloaded successfully')
                    } catch (error) {
                        toast.error(`Reload failed: ${error instanceof Error ? error.message : 'Unknown error'}`)
                    }
                }}
                disabled={reloadMutation.isPending}
                className='shrink-0 rounded-xs border border-warning-border px-2 py-1 text-warning hover:bg-warning-surface disabled:cursor-not-allowed disabled:opacity-50'
            >
                {reloadMutation.isPending ? 'Reloading...' : 'Reload config'}
            </button>
        </div>
    )
}
