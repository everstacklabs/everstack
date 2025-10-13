import { createFileRoute } from '@tanstack/react-router'
import { useState } from 'react'
import { useConfiguredProviders, useDeleteProvider } from '@/hooks/vault/use-providers'
import { ProviderCard, ConfigureProviderDialog } from '@/components/providers'
import { CatalogUpdateBanner } from '@/components/catalog'
import { Iconify } from '@everstack/ui/icons'
import { Button, Loader } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'

const { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter } = ui

export const Route = createFileRoute('/vault/llm-providers/')({
    component: LLMProvidersPage,
})

function LLMProvidersPage() {
    const { data, isLoading, error } = useConfiguredProviders()
    const providers = data?.providers || []
    const [configureDialogOpen, setConfigureDialogOpen] = useState(false)
    const [selectedProviderName, setSelectedProviderName] = useState<string | null>(null)
    const [deleteConfirmProvider, setDeleteConfirmProvider] = useState<string | null>(null)
    const deleteProviderMutation = useDeleteProvider()

    const handleConfigure = (providerName: string) => {
        setSelectedProviderName(providerName)
        setConfigureDialogOpen(true)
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
    const configuredProviders = providers
        .filter(p => p.isConfigured)
        .sort((a, b) => (a.catalog?.displayName || '').localeCompare(b.catalog?.displayName || ''))
    const unconfiguredProviders = providers
        .filter(p => !p.isConfigured)
        .sort((a, b) => (a.catalog?.displayName || '').localeCompare(b.catalog?.displayName || ''))

    return (
        <div className='flex flex-col w-full px-2'>
            {/* Loading State */}
            {isLoading && (
                <div className='flex-1 flex items-center justify-center'>
                    <Loader loaderText='Loading providers...' />
                </div>
            )}

            {/* Error State */}
            {error && (
                <div className='flex-1 flex items-center justify-center text-red-400'>
                    Error loading providers: {error.message}
                </div>
            )}

            {/* Content */}
            {!isLoading && !error && (
                <div className='space-y-8'>
                    {/* Header with Catalog Update Banner and Settings */}
                    <CatalogUpdateBanner />

                    {/* Configured Providers Section */}
                    {configuredProviders.length > 0 && (
                        <div className='space-y-4'>
                            <div className='flex items-center justify-between'>
                                <h2 className='text-xl font-semibold text-white'>
                                    Configured Providers
                                </h2>
                                <span className='text-sm text-white/60'>
                                    {configuredProviders.length} provider{configuredProviders.length !== 1 ? 's' : ''}
                                </span>
                            </div>
                            <div className='grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4'>
                                {configuredProviders.map((provider) => (
                                    <ProviderCard
                                        key={provider.catalog?.name}
                                        provider={provider}
                                        onConfigure={handleConfigure}
                                        onDelete={(name) => setDeleteConfirmProvider(name)}
                                    />
                                ))}
                            </div>
                        </div>
                    )}

                    {/* Available Providers Section */}
                    {unconfiguredProviders.length > 0 && (
                        <div className='space-y-4'>
                            <div className='flex items-center justify-between'>
                                <h2 className='text-xl font-semibold text-white'>
                                    Available Providers
                                </h2>
                                <span className='text-sm text-white/60'>
                                    {unconfiguredProviders.length} provider{unconfiguredProviders.length !== 1 ? 's' : ''} available
                                </span>
                            </div>
                            <div className='grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4'>
                                {unconfiguredProviders.map((provider) => (
                                    <ProviderCard
                                        key={provider.catalog?.name}
                                        provider={provider}
                                        onConfigure={handleConfigure}
                                        onDelete={(name) => setDeleteConfirmProvider(name)}
                                    />
                                ))}
                            </div>
                        </div>
                    )}

                    {/* Empty State */}
                    {providers.length === 0 && (
                        <div className='flex-1 flex flex-col h-full items-center justify-center text-white/70 gap-4 py-20'>
                            <div className='text-center flex flex-col justify-center items-center space-y-2'>
                                <span className='bg-brand-secondary-200 rounded-md p-2 inline-block mb-4'>
                                    <Iconify.Icon icon="hugeicons:ai-cloud-01" className='size-10 text-brand-secondary-700' />
                                </span>
                                <h3 className='text-lg font-medium text-white'>No providers available</h3>
                                <p className='text-sm w-2/3 mb-4 text-center text-white/60'>
                                    No LLM providers found in the catalog
                                </p>
                            </div>
                        </div>
                    )}
                </div>
            )}

            {/* Configure Provider Dialog */}
            <ConfigureProviderDialog
                open={configureDialogOpen}
                onOpenChange={(open) => {
                    setConfigureDialogOpen(open)
                    if (!open) setSelectedProviderName(null)
                }}
                providerName={selectedProviderName}
            />

            {/* Delete Confirmation Dialog */}
            <Dialog open={!!deleteConfirmProvider} onOpenChange={(open) => !open && setDeleteConfirmProvider(null)}>
                <DialogContent className="bg-brand-main-800 border-brand-main-500">
                    <DialogHeader className='flex flex-col gap-2 space-y-4'>
                        <DialogTitle className="text-white text-left">Delete Provider Configuration</DialogTitle>
                        <DialogDescription className="text-white/60 text-left">
                            Are you sure you want to delete the configuration for{' '}
                            <span className="font-semibold text-white">
                                {providers.find(p => p.catalog?.name === deleteConfirmProvider)?.catalog?.displayName}
                            </span>
                            ? This will remove the API key and all model configurations.
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button
                            variant="ghost"
                            onClick={() => setDeleteConfirmProvider(null)}
                            className="text-white hover:bg-brand-main-700"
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
