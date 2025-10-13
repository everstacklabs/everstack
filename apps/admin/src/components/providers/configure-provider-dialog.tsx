import { useState, useEffect } from 'react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { useConfigureProvider, useProvider } from '@/hooks/vault/use-providers'
import type { ConfigureProviderParams } from '@/server/providers'
import { toast } from '@everstack/ui/components'
import { cn } from '@everstack/utils/functions/cn'
import { ModelDiscoveryDialog } from './model-discovery-dialog'
import { useCustomModels } from '@/hooks/use-model-discovery'
import { APIKeyRow } from './api-key-row'
import {
    useProviderAPIKeys,
    useAddProviderAPIKey,
    useUpdateAPIKeyWeight,
    useToggleAPIKey,
    useDeleteProviderAPIKey,
} from '@/hooks/vault/use-provider-api-keys'

const { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter, Button, Input, Label } = ui

interface ConfigureProviderDialogProps {
    open: boolean
    onOpenChange: (open: boolean) => void
    providerName: string | null
}

export function ConfigureProviderDialog({ open, onOpenChange, providerName }: ConfigureProviderDialogProps) {
    const [apiKey, setApiKey] = useState('')
    const [customBaseUrl, setCustomBaseUrl] = useState('')
    const [selectedModels, setSelectedModels] = useState<Set<string>>(new Set())
    const [discoveryDialogOpen, setDiscoveryDialogOpen] = useState(false)
    const [showAddKeyForm, setShowAddKeyForm] = useState(false)
    const [newKeyName, setNewKeyName] = useState('')
    const [newKeyValue, setNewKeyValue] = useState('')
    const [newKeyWeight, setNewKeyWeight] = useState(1)

    const { data: providerData, isLoading: isLoadingProvider } = useProvider(providerName ?? undefined)
    const configureProviderMutation = useConfigureProvider()
    const { data: customModelsData } = useCustomModels(providerName || undefined)

    const providerStatus = providerData?.provider
    const catalog = providerStatus?.catalog
    const configuration = providerStatus?.configuration
    const providerConfigId = configuration?.id

    // API Key Management Hooks
    const { data: apiKeysData } = useProviderAPIKeys(providerConfigId || '')
    const addKeyMutation = useAddProviderAPIKey()
    const updateWeightMutation = useUpdateAPIKeyWeight()
    const toggleKeyMutation = useToggleAPIKey()
    const deleteKeyMutation = useDeleteProviderAPIKey()

    const apiKeys = apiKeysData?.keys || []

    // Check if this is a meta-provider that supports model discovery
    const isMetaProvider = catalog?.providerType === 'meta'
    const supportsDiscovery = catalog?.supportsModelDiscovery === true
    const customModels = customModelsData?.models || []

    // Reset form when provider changes or dialog opens
    useEffect(() => {
        if (open && providerStatus) {
            setApiKey('')
            setCustomBaseUrl(configuration?.customBaseUrl || '')
            setSelectedModels(new Set(configuration?.enabledModels || []))
            setShowAddKeyForm(false)
            setNewKeyName('')
            setNewKeyValue('')
            setNewKeyWeight(1)
        }
    }, [open, providerStatus, configuration])

    // API Key Management Handlers
    const handleAddKey = async (e: React.FormEvent) => {
        e.preventDefault()
        if (!providerConfigId || !newKeyName.trim() || !newKeyValue.trim()) {
            toast.error('Please fill in all API key fields')
            return
        }

        try {
            await addKeyMutation.mutateAsync({
                providerConfigId,
                keyName: newKeyName.trim(),
                apiKey: newKeyValue.trim(),
                weight: newKeyWeight,
            })
            toast.success(`API key "${newKeyName}" added successfully`)
            setShowAddKeyForm(false)
            setNewKeyName('')
            setNewKeyValue('')
            setNewKeyWeight(1)
        } catch (error) {
            toast.error(`Failed to add API key: ${error instanceof Error ? error.message : 'Unknown error'}`)
        }
    }

    const handleUpdateWeight = async (keyId: string, weight: number) => {
        try {
            await updateWeightMutation.mutateAsync({ keyId, weight })
            toast.success('API key weight updated')
        } catch (error) {
            toast.error(`Failed to update weight: ${error instanceof Error ? error.message : 'Unknown error'}`)
        }
    }

    const handleToggleKey = async (keyId: string, isActive: boolean) => {
        try {
            await toggleKeyMutation.mutateAsync({ keyId, isActive })
            toast.success(`API key ${isActive ? 'activated' : 'deactivated'}`)
        } catch (error) {
            toast.error(`Failed to toggle API key: ${error instanceof Error ? error.message : 'Unknown error'}`)
        }
    }

    const handleDeleteKey = async (keyId: string) => {
        if (!confirm('Are you sure you want to delete this API key?')) return

        try {
            await deleteKeyMutation.mutateAsync({ keyId })
            toast.success('API key deleted successfully')
        } catch (error) {
            toast.error(`Failed to delete API key: ${error instanceof Error ? error.message : 'Unknown error'}`)
        }
    }

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault()

        // Only require API key for initial configuration (when no config ID exists)
        if (!providerName || (!providerConfigId && !apiKey.trim())) {
            toast.error('Please provide an API key for initial configuration')
            return
        }

        if (selectedModels.size === 0) {
            toast.error('Please select at least one model')
            return
        }

        const params: ConfigureProviderParams = {
            providerName,
            apiKey: apiKey.trim() || undefined, // Optional for already saved providers
            enabledModels: Array.from(selectedModels),
            customBaseUrl: customBaseUrl.trim() || undefined,
        }

        try {
            await configureProviderMutation.mutateAsync(params)
            toast.success(`${catalog?.displayName || providerName} configured successfully`)
            onOpenChange(false)
        } catch (error) {
            toast.error(`Failed to configure provider: ${error instanceof Error ? error.message : 'Unknown error'}`)
        }
    }

    const toggleModel = (modelName: string) => {
        setSelectedModels(prev => {
            const newSet = new Set(prev)
            if (newSet.has(modelName)) {
                newSet.delete(modelName)
            } else {
                newSet.add(modelName)
            }
            return newSet
        })
    }

    const selectAllModels = () => {
        if (catalog?.models) {
            setSelectedModels(new Set(catalog.models.map(m => m.name)))
        }
    }

    const deselectAllModels = () => {
        setSelectedModels(new Set())
    }

    return (
        <>
            <Dialog open={open} onOpenChange={onOpenChange}>
                <DialogContent className="bg-brand-main-900 border-brand-main-500 max-w-2xl max-h-[80vh] overflow-y-auto">
                    <DialogHeader>
                        <DialogTitle className="text-white">
                            Configure {catalog?.displayName || providerName}
                        </DialogTitle>
                        <DialogDescription className="text-white/60">
                            Set up your API credentials and select which models to enable for this provider.
                        </DialogDescription>
                    </DialogHeader>

                    {isLoadingProvider ? (
                        <div className="flex items-center justify-center py-8">
                            <div className="text-white/60">Loading provider details...</div>
                        </div>
                    ) : (
                        <form onSubmit={handleSubmit} className="space-y-6">
                            {/* API Key Input - Show only if provider not yet saved to DB */}
                            {!providerConfigId && (
                                <div className="space-y-2">
                                    <Label htmlFor="apiKey" className="text-white">
                                        API Key <span className="text-red-400">*</span>
                                    </Label>
                                    <div className="relative">
                                        <Input
                                            id="apiKey"
                                            type="password"
                                            value={apiKey}
                                            onChange={(e) => setApiKey(e.target.value)}
                                            placeholder="Enter your API key"
                                            className="bg-brand-main-700 border-brand-main-500 text-white placeholder:text-white/40"
                                            required
                                        />
                                        <div className="absolute right-3 top-1/2 -translate-y-1/2">
                                            <Iconify.Icon icon="heroicons:key" className="size-4 text-white/40" />
                                        </div>
                                    </div>
                                    <p className="text-xs text-white/50">
                                        Your API key is encrypted and stored securely
                                    </p>
                                </div>
                            )}

                            {/* Multi-API Key Management - Show only if provider has been saved */}
                            {providerConfigId && (
                                <div className="space-y-3">
                                    <div className="flex items-center justify-between">
                                        <Label className="text-white">API Keys</Label>
                                        <Button
                                            type="button"
                                            variant="ghost"
                                            size="sm"
                                            onClick={() => setShowAddKeyForm(!showAddKeyForm)}
                                            className="text-blue-400 hover:text-blue-300 hover:bg-blue-500/10"
                                        >
                                            <Iconify.Icon icon={showAddKeyForm ? "heroicons:x-mark" : "heroicons:plus"} className="size-4 mr-1" />
                                            {showAddKeyForm ? 'Cancel' : 'Add Key'}
                                        </Button>
                                    </div>

                                    {/* Add New Key Form */}
                                    {showAddKeyForm && (
                                        <form onSubmit={handleAddKey} className="border border-brand-main-500 rounded-md p-4 space-y-3 bg-brand-main-800/50">
                                            <div className="space-y-2">
                                                <Label htmlFor="newKeyName" className="text-white text-sm">Key Name</Label>
                                                <Input
                                                    id="newKeyName"
                                                    value={newKeyName}
                                                    onChange={(e) => setNewKeyName(e.target.value)}
                                                    placeholder="e.g., Production Key, Backup Key"
                                                    className="bg-brand-main-700 border-brand-main-500 text-white placeholder:text-white/40"
                                                    required
                                                />
                                            </div>
                                            <div className="space-y-2">
                                                <Label htmlFor="newKeyValue" className="text-white text-sm">API Key</Label>
                                                <Input
                                                    id="newKeyValue"
                                                    type="password"
                                                    value={newKeyValue}
                                                    onChange={(e) => setNewKeyValue(e.target.value)}
                                                    placeholder="Enter API key"
                                                    className="bg-brand-main-700 border-brand-main-500 text-white placeholder:text-white/40"
                                                    required
                                                />
                                            </div>
                                            <div className="space-y-2">
                                                <Label htmlFor="newKeyWeight" className="text-white text-sm">Weight (for load balancing)</Label>
                                                <Input
                                                    id="newKeyWeight"
                                                    type="number"
                                                    min="1"
                                                    value={newKeyWeight}
                                                    onChange={(e) => setNewKeyWeight(parseInt(e.target.value) || 1)}
                                                    className="bg-brand-main-700 border-brand-main-500 text-white"
                                                />
                                                <p className="text-xs text-white/50">Higher weight = more traffic</p>
                                            </div>
                                            <Button
                                                type="submit"
                                                size="sm"
                                                disabled={addKeyMutation.isPending}
                                                className="w-full"
                                            >
                                                {addKeyMutation.isPending ? (
                                                    <>
                                                        <Iconify.Icon icon="heroicons:arrow-path" className="size-4 animate-spin mr-2" />
                                                        Adding...
                                                    </>
                                                ) : (
                                                    <>
                                                        <Iconify.Icon icon="heroicons:plus" className="size-4 mr-2" />
                                                        Add API Key
                                                    </>
                                                )}
                                            </Button>
                                        </form>
                                    )}

                                    {/* Existing API Keys List */}
                                    <div className="space-y-2">
                                        {apiKeys.length > 0 ? (
                                            apiKeys.map((key) => (
                                                <APIKeyRow
                                                    key={key.id}
                                                    apiKey={key}
                                                    onUpdateWeight={handleUpdateWeight}
                                                    onToggle={handleToggleKey}
                                                    onDelete={handleDeleteKey}
                                                />
                                            ))
                                        ) : (
                                            <div className="text-center text-white/50 py-4 border border-brand-main-500 rounded-md bg-brand-main-900/50">
                                                No API keys configured yet. Click "Add Key" to get started.
                                            </div>
                                        )}
                                    </div>
                                </div>
                            )}

                            {/* Custom Base URL (Optional) */}
                            <div className="space-y-2">
                                <Label htmlFor="baseUrl" className="text-white">
                                    Custom Base URL (Optional)
                                </Label>
                                <Input
                                    id="baseUrl"
                                    type="url"
                                    value={customBaseUrl}
                                    onChange={(e) => setCustomBaseUrl(e.target.value)}
                                    placeholder={catalog?.baseUrl || 'https://api.example.com/v1'}
                                    className="bg-brand-main-700 border-brand-main-500 text-white placeholder:text-white/40"
                                />
                                <p className="text-xs text-white/50">
                                    Leave empty to use the default: {catalog?.baseUrl}
                                </p>
                            </div>

                            {/* Model Selection */}
                            <div className="space-y-3">
                                <div className="flex items-center justify-between">
                                    <Label className="text-white">
                                        Enabled Models <span className="text-red-400">*</span>
                                    </Label>
                                    <div className="flex gap-2 items-center">
                                        <button
                                            type="button"
                                            onClick={selectAllModels}
                                            className="text-xs text-blue-400 hover:text-blue-300 transition-colors"
                                        >
                                            Select All
                                        </button>
                                        <span className="text-white/30">|</span>
                                        <button
                                            type="button"
                                            onClick={deselectAllModels}
                                            className="text-xs text-blue-400 hover:text-blue-300 transition-colors"
                                        >
                                            Deselect All
                                        </button>
                                        {isMetaProvider && (
                                            <>
                                                <span className="text-white/30">|</span>
                                                <button
                                                    type="button"
                                                    onClick={() => setDiscoveryDialogOpen(true)}
                                                    className="text-xs text-green-400 hover:text-green-300 transition-colors flex items-center gap-1"
                                                >
                                                    <Iconify.Icon icon="heroicons:plus-circle" className="size-3" />
                                                    Discover Models
                                                </button>
                                            </>
                                        )}
                                    </div>
                                </div>

                                <div className="border border-brand-main-500 rounded-md p-3 space-y-2.5 max-h-60 overflow-y-auto bg-brand-main-900/50 scrollbar-macos">
                                    {/* Catalog Models */}
                                    {catalog?.models && catalog.models.length > 0 && catalog.models.map((model) => (
                                        <button
                                            key={model.name}
                                            type="button"
                                            onClick={() => toggleModel(model.name)}
                                            className={cn(
                                                'w-full flex items-start gap-3 p-3 rounded-sm transition-all text-left',
                                                selectedModels.has(model.name)
                                                    ? 'bg-blue-600/20 border border-blue-500/50 ring-1 ring-blue-500/30'
                                                    : 'bg-brand-main-700 border border-brand-main-600 hover:bg-brand-main-600'
                                            )}
                                        >
                                            <div className="flex items-center justify-center mt-0.5">
                                                {selectedModels.has(model.name) ? (
                                                    <Iconify.Icon icon="heroicons:check-circle-solid" className="size-5 text-blue-400" />
                                                ) : (
                                                    <div className="size-5 rounded-full border-2 border-brand-main-400" />
                                                )}
                                            </div>
                                            <div className="flex items-start justify-between w-full">
                                                <div className="text-white font-medium text-sm">
                                                    {model.displayName}
                                                    <p className="text-xs text-white/50 truncate">
                                                        {model.name}
                                                    </p>
                                                </div>
                                                {model.maxTokens && (
                                                    <p className="text-xs text-white/40">
                                                        Max tokens: {model.maxTokens.toString()}
                                                    </p>
                                                )}
                                            </div>
                                        </button>
                                    ))}

                                    {/* Custom Models */}
                                    {customModels.length > 0 && customModels.map((model) => (
                                        <button
                                            key={model.modelName}
                                            type="button"
                                            onClick={() => toggleModel(model.modelName)}
                                            className={cn(
                                                'w-full flex items-start gap-3 p-3 rounded-sm transition-all text-left',
                                                selectedModels.has(model.modelName)
                                                    ? 'bg-green-600/20 border border-green-500/50 ring-1 ring-green-500/30'
                                                    : 'bg-brand-main-700 border border-brand-main-600 hover:bg-brand-main-600'
                                            )}
                                        >
                                            <div className="flex items-center justify-center mt-0.5">
                                                {selectedModels.has(model.modelName) ? (
                                                    <Iconify.Icon icon="heroicons:check-circle-solid" className="size-5 text-green-400" />
                                                ) : (
                                                    <div className="size-5 rounded-full border-2 border-brand-main-400" />
                                                )}
                                            </div>
                                            <div className="flex-1 min-w-0">
                                                <div className="text-white font-medium text-sm flex items-center gap-2">
                                                    {model.displayName}
                                                    <span className="text-[10px] px-1.5 py-0.5 rounded bg-green-500/20 text-green-400">Custom</span>
                                                </div>
                                                <p className="text-xs text-white/50 truncate">
                                                    {model.modelName}
                                                </p>
                                            </div>
                                        </button>
                                    ))}

                                    {/* No Models Available */}
                                    {(!catalog?.models || catalog.models.length === 0) && customModels.length === 0 && (
                                        <div className="text-center text-white/50 py-4">
                                            {isMetaProvider ? 'No models configured. Click "Discover Models" to add some.' : 'No models available for this provider'}
                                        </div>
                                    )}
                                </div>

                                <p className="text-xs text-white/50">
                                    Selected: {selectedModels.size} of {catalog?.models?.length || 0} models
                                </p>
                            </div>

                            <DialogFooter>
                                <Button
                                    type="button"
                                    variant="ghost"
                                    onClick={() => onOpenChange(false)}
                                    className="text-white hover:bg-brand-main-700"
                                >
                                    Cancel
                                </Button>
                                <Button
                                    type="submit"
                                    disabled={configureProviderMutation.isPending || (!providerConfigId && !apiKey.trim()) || selectedModels.size === 0}
                                >
                                    {configureProviderMutation.isPending ? (
                                        <>
                                            <Iconify.Icon icon="heroicons:arrow-path" className="size-4 animate-spin mr-2" />
                                            Saving...
                                        </>
                                    ) : (
                                        <>
                                            <Iconify.Icon icon="heroicons:check" className="size-4 mr-2" />
                                            Save Configuration
                                        </>
                                    )}
                                </Button>
                            </DialogFooter>
                        </form>
                    )}
                </DialogContent>
            </Dialog>

            {/* Model Discovery Dialog for Meta-Providers */}
            {isMetaProvider && providerName && (
                <ModelDiscoveryDialog
                    open={discoveryDialogOpen}
                    onOpenChange={setDiscoveryDialogOpen}
                    providerName={providerName}
                    providerDisplayName={catalog?.displayName || providerName}
                    supportsDiscovery={supportsDiscovery}
                />
            )}
        </>
    )
}

