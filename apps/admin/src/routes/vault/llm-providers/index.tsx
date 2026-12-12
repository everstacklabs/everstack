import { createFileRoute } from '@tanstack/react-router'
import { useState } from 'react'
import { z } from 'zod'
import {
    useConfiguredProviders,
    useToggleProvider,
    useDeleteProvider,
    useSyncStatus,
    useReloadConfig,
    providerKeys,
} from '@/hooks/vault/use-providers'
import { ConfigureProviderSheet, ProvidersTable, type ProviderView } from '@/components/providers'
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
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { replayMask } from '@/lib/replay-privacy'
import {
    PrimaryAction,
    FilterMenu,
    OverflowMenu,
    ToolbarSearch,
    type FilterDimension,
} from '@/components/layout/shell/toolbar-controls'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'

const { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter } = ui

const PROVIDER_TABS = ['configured', 'available'] as const
type ProviderTab = (typeof PROVIDER_TABS)[number]

const capabilities = ['chat', 'vision', 'functionCalling', 'embeddings', 'streaming'] as const
const capabilityLabels = {
    chat: 'Chat',
    vision: 'Vision',
    functionCalling: 'Tools',
    embeddings: 'Embeddings',
    streaming: 'Streaming',
}

const providersSearchSchema = z.object({
    capability: z.enum(capabilities).optional().catch(undefined),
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
    const { data, isLoading, error, refetch } = useConfiguredProviders()
    const [cloudManaged] = useState(isCloudManaged)
    const providers = data?.providers || []
    const [view, setView] = useState<ProviderView>('connection')
    const [changingDefault, setChangingDefault] = useState(false)
    const [selectedProviderName, setSelectedProviderName] = useState<string | null>(null)
    const [deleteConfirmProvider, setDeleteConfirmProvider] = useState<string | null>(null)
    const [syncSettingsOpen, setSyncSettingsOpen] = useState(false)
    const deleteProviderMutation = useDeleteProvider()
    const toggleProviderMutation = useToggleProvider()
    const queryClient = useQueryClient()

    const handleConfigure = (providerName: string, initialView: ProviderView) => {
        setSelectedProviderName(providerName)
        setView(initialView)
    }

    const handleToggle = async (providerName: string, isActive: boolean) => {
        const provider = providers.find((p) => p.catalog?.name === providerName)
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
            setChangingDefault(true)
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
                const configuredProviders = providers.filter((p) => p.isConfigured)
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

            toast.success(
                setAsDefault
                    ? `${providerName} set as default provider`
                    : `${providerName} removed as default provider`,
            )
        } catch (error) {
            toast.error('Could not update the default provider.')
        } finally {
            setChangingDefault(false)
        }
    }

    const handleDelete = async (providerName: string) => {
        const provider = providers.find((p) => p.catalog?.name === providerName)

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
    const configuredProviders = providers
        .filter((p) => p.isConfigured)
        .sort(
            (a, b) =>
                Number(b.configuration?.customSettings.default === 'true') -
                    Number(a.configuration?.customSettings.default === 'true') || byName(a, b),
        )
    const catalog = [...providers].sort(byName)

    // With no view chosen, open where there is something: configured
    // providers once there are any, the catalog before that.
    const tab: ProviderTab = search.tab ?? (configuredProviders.length > 0 || isLoading ? 'configured' : 'available')
    const update = (patch: Partial<z.infer<typeof providersSearchSchema>>) =>
        navigate({ search: (prev) => ({ ...prev, ...patch }), replace: true })

    const inView = tab === 'configured' ? configuredProviders : catalog
    const query = (search.search ?? '').trim()
    const byProvider = (p: (typeof providers)[number]) =>
        [p.catalog?.displayName, p.catalog?.name].some((v) => v?.toLowerCase().includes(query.toLowerCase()))
    const selected = providers.find((p) => p.catalog?.name === selectedProviderName)
    const shown = inView.filter((p) => {
        if (tab === 'configured' && search.status && (search.status === 'enabled') !== p.isActive) return false
        if (tab === 'available' && search.capability && !p.catalog?.capabilities?.[search.capability]) return false
        return !query || byProvider(p) || catalogMatches(p.catalog?.models, query).length > 0
    })
    const switchView = (tab: ProviderTab) => update({ tab, status: undefined, capability: undefined })
    const showCatalog = () => switchView('available')

    const filters: FilterDimension[] = []
    if (tab === 'available' && catalog.length) {
        filters.push({
            key: 'capability',
            label: 'Provider capability',
            value: search.capability,
            options: capabilities.map((value) => ({
                value,
                label: capabilityLabels[value],
                count: catalog.filter((p) => p.catalog?.capabilities?.[value]).length,
            })),
            onChange: (value) =>
                update({
                    capability: value as (typeof capabilities)[number] | undefined,
                }),
        })
    } else if (tab === 'configured' && configuredProviders.length) {
        filters.push({
            key: 'status',
            label: 'Status',
            value: search.status,
            options: [
                {
                    value: 'enabled',
                    label: 'Enabled',
                    count: configuredProviders.filter((p) => p.isActive).length,
                },
                {
                    value: 'disabled',
                    label: 'Disabled',
                    count: configuredProviders.filter((p) => !p.isActive).length,
                },
            ],
            onChange: (status) => update({ status: status as 'enabled' | 'disabled' | undefined }),
        })
    }

    return (
        <div className="flex min-h-0 w-full flex-1 flex-col">
            <PageToolbar>
                <PageViews<ProviderTab>
                    label="Provider views"
                    value={tab}
                    onChange={switchView}
                    tabs={[
                        {
                            key: 'configured',
                            label: 'Connected',
                            count: data ? configuredProviders.length : undefined,
                        },
                        {
                            key: 'available',
                            label: 'Catalog',
                            count: data ? catalog.length : undefined,
                        },
                    ]}
                />
            </PageToolbar>
            <PageTabsTrailing>
                <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
                    {(inView.length > 0 || !!search.search) && (
                        <ToolbarSearch
                            label="Search providers and models"
                            placeholder="Provider or model…"
                            value={search.search ?? ''}
                            onChange={(q) => update({ search: q || undefined })}
                            compact
                        />
                    )}
                    <FilterMenu compact dimensions={filters} />
                    {tab === 'configured' && (
                        <PrimaryAction label="Connect provider" className="h-7" onClick={showCatalog} />
                    )}
                    <OverflowMenu
                        actions={[
                            {
                                key: 'catalog-sync',
                                label: 'Catalog sync',
                                icon: <Iconify.Icon icon="ri:refresh-line" />,
                                onSelect: () => setSyncSettingsOpen(true),
                            },
                        ]}
                    />
                </div>
            </PageTabsTrailing>
            <CatalogSyncSettings open={syncSettingsOpen} onOpenChange={setSyncSettingsOpen} />

            {isLoading && (
                <SkelRows
                    count={8}
                    label="Loading providers"
                    lead="tile"
                    lines={2}
                    meta
                    trail="icon"
                    flush
                    className="es-rule-b"
                />
            )}

            {error && (
                <ListEmpty
                    icon="lucide:triangle-alert"
                    title="Could not load providers"
                    action={
                        <Button variant="outline" onClick={() => void refetch()}>
                            Try again
                        </Button>
                    }
                >
                    Check your connection and try again.
                </ListEmpty>
            )}

            {!isLoading && !error && (
                <div className="min-h-0 flex-1 overflow-y-auto">
                    <CatalogUpdateBanner />
                    {!cloudManaged && <SelfHostedConfigSyncNotice />}

                    {providers.length === 0 ? (
                        <ListEmpty icon="hugeicons:ai-cloud-01" title="No providers available">
                            No LLM providers were found in the catalog.
                        </ListEmpty>
                    ) : inView.length === 0 ? (
                        <ListEmpty
                            title="No providers connected"
                            icon="lucide:plug"
                            action={<Button onClick={showCatalog}>Connect provider</Button>}
                        >
                            Choose a provider, add its key and select the models the gateway can use.
                        </ListEmpty>
                    ) : shown.length === 0 ? (
                        <ListEmpty
                            icon="lucide:search"
                            title="No providers match"
                            action={
                                <div className="flex gap-2">
                                    {tab === 'configured' && query && (
                                        <Button onClick={showCatalog}>Search catalog</Button>
                                    )}
                                    <Button
                                        variant="outline"
                                        onClick={() =>
                                            update({
                                                search: undefined,
                                                status: undefined,
                                                capability: undefined,
                                            })
                                        }
                                    >
                                        Clear search and filters
                                    </Button>
                                </div>
                            }
                        />
                    ) : (
                        <ProvidersTable
                            providers={shown}
                            query={query}
                            filtered={tab === 'configured' ? !!search.status : !!search.capability}
                            busy={
                                changingDefault || toggleProviderMutation.isPending || deleteProviderMutation.isPending
                            }
                            canUnsetDefault={configuredProviders.length > 1}
                            onConfigure={handleConfigure}
                            onToggle={handleToggle}
                            onDelete={(name: string) => setDeleteConfirmProvider(name)}
                            onToggleDefault={handleToggleDefault}
                            isConfiguredTable={tab === 'configured'}
                        />
                    )}
                </div>
            )}

            {/* Configure Provider Sheet */}
            <ConfigureProviderSheet
                open={!!selectedProviderName}
                onOpenChange={(open) => {
                    if (!open) setSelectedProviderName(null)
                }}
                providerName={selectedProviderName}
                initialView={view}
                initialModelSearch={query && selected && !byProvider(selected) ? query : ''}
            />

            {/* Delete Confirmation Dialog */}
            <Dialog open={!!deleteConfirmProvider} onOpenChange={(open) => !open && setDeleteConfirmProvider(null)}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Delete provider configuration?</DialogTitle>
                        <DialogDescription>
                            This removes the keys and model settings for{' '}
                            {providers.find((p) => p.catalog?.name === deleteConfirmProvider)?.catalog?.displayName}.
                            Requests using this connection may fail.
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button
                            variant="outline"
                            disabled={deleteProviderMutation.isPending}
                            onClick={() => setDeleteConfirmProvider(null)}
                        >
                            Cancel
                        </Button>
                        <Button
                            variant="destructive"
                            onClick={() => deleteConfirmProvider && handleDelete(deleteConfirmProvider)}
                            disabled={deleteProviderMutation.isPending}
                        >
                            {deleteProviderMutation.isPending ? 'Deleting…' : 'Delete configuration'}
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
        <div className="es-rule-b flex items-center justify-between gap-3 px-4 py-3 text-xs text-brand-main-200">
            <div>
                <p className="font-medium text-brand-main-50">Provider file changed</p>
                <p className="mt-0.5">Reload to apply the latest settings from gateway.yaml.</p>
            </div>
            <Button
                size="sm"
                variant="outline"
                onClick={async () => {
                    try {
                        await reloadMutation.mutateAsync()
                        toast.success('Config reloaded successfully')
                    } catch (error) {
                        toast.error(`Reload failed: ${error instanceof Error ? error.message : 'Unknown error'}`)
                    }
                }}
                disabled={reloadMutation.isPending}
            >
                {reloadMutation.isPending ? 'Reloading…' : 'Reload config'}
            </Button>
        </div>
    )
}
