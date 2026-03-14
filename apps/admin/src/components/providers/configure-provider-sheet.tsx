import { useState, useEffect, useCallback } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { ui, useCopyToClipboard } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { useConfigureProvider, useProvider, providerKeys } from '@/hooks/vault/use-providers'
import type { ConfigureProviderParams } from '@/server/providers'
import { toast } from '@everstack/ui/components'
import { cn } from '@everstack/utils/functions/cn'
import { ModelDiscoveryDialog } from './model-discovery-dialog'
import { useCustomModels } from '@/hooks/use-model-discovery'
import { APIKeyRow } from './api-key-row'
import { ProviderDisplay } from './provider-icon'
import {
    useProviderAPIKeys,
    useAddProviderAPIKey,
    useUpdateAPIKeyWeight,
    useToggleAPIKey,
    useDeleteProviderAPIKey,
} from '@/hooks/vault/use-provider-api-keys'

const {
    Sheet, SheetContent, SheetHeader, SheetTitle, SheetDescription, SheetFooter,
    Button, Input, Label, Tabs, TabsList, TabsTrigger, TabsContent, Slider, InputWithIcon, Checkbox } = ui

interface ConfigureProviderSheetProps {
    open: boolean
    onOpenChange: (open: boolean) => void
    providerName: string | null
}

export function ConfigureProviderSheet({ open, onOpenChange, providerName }: ConfigureProviderSheetProps) {
    const queryClient = useQueryClient()
    const [activeTab, setActiveTab] = useState('general')

    // General Settings
    const [customBaseUrl, setCustomBaseUrl] = useState('')
    const [isDefaultProvider, setIsDefaultProvider] = useState<boolean>(false)
    const [defaultModel, setDefaultModel] = useState<string>('')
    const [selectedModels, setSelectedModels] = useState<Set<string>>(new Set())

    // Parameters Settings
    const [maxTokens, setMaxTokens] = useState(4096)
    const [temperature, setTemperature] = useState<number | undefined>(undefined)
    const [topP, setTopP] = useState<number | undefined>(undefined)
    const [frequencyPenalty, setFrequencyPenalty] = useState<number | undefined>(undefined)
    const [presencePenalty, setPresencePenalty] = useState<number | undefined>(undefined)

    // UI State
    const [discoveryDialogOpen, setDiscoveryDialogOpen] = useState(false)
    const [showAddKeyForm, setShowAddKeyForm] = useState(false)
    const [newKeyName, setNewKeyName] = useState('')
    const [newKeyValue, setNewKeyValue] = useState('')
    const [newKeyWeight, setNewKeyWeight] = useState(1)
    const [modelSearchQuery, setModelSearchQuery] = useState('')
    const [copy] = useCopyToClipboard()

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

    // 1. Deduplicate Catalog Models
    const uniqueCatalogModelsMap = new Map();
    (catalog?.models || []).forEach(m => uniqueCatalogModelsMap.set(m.name, m));
    const uniqueCatalogModelsList = Array.from(uniqueCatalogModelsMap.values());

    // 2. Build Set of keys that will be rendered
    const renderedCatalogKeys = new Set(uniqueCatalogModelsList.map(m => m.name));

    // 3. Deduplicate Custom Models and filter out collisions
    const uniqueCustomModelsMap = new Map();
    (customModelsData?.models || []).forEach(m => {
        // Only add if not in catalog AND not already in custom map
        if (!renderedCatalogKeys.has(m.modelName)) {
            uniqueCustomModelsMap.set(m.modelName, m);
        }
    });
    const uniqueCustomModelsList = Array.from(uniqueCustomModelsMap.values());

    // 4. Filter models based on search query
    const searchLower = modelSearchQuery.toLowerCase().trim();
    const filteredCatalogModels = searchLower
        ? uniqueCatalogModelsList.filter(m =>
            m.name.toLowerCase().includes(searchLower) ||
            m.displayName.toLowerCase().includes(searchLower)
        )
        : uniqueCatalogModelsList;

    const filteredCustomModels = searchLower
        ? uniqueCustomModelsList.filter(m =>
            m.modelName.toLowerCase().includes(searchLower) ||
            m.displayName.toLowerCase().includes(searchLower)
        )
        : uniqueCustomModelsList;

    // Reset form when provider changes or dialog opens
    useEffect(() => {
        if (open && providerStatus) {
            // General
            setCustomBaseUrl(configuration?.customBaseUrl || catalog?.baseUrl || '')
            setIsDefaultProvider(configuration?.customSettings?.default === 'true')
            setDefaultModel(configuration?.customSettings?.default_alias || '')
            setSelectedModels(new Set(configuration?.enabledModels || []))

            // Parameters
            setMaxTokens(parseInt(configuration?.customSettings?.max_tokens || '4096'))

            const temp = configuration?.customSettings?.temperature
            setTemperature(temp ? parseFloat(temp) : undefined)

            const tp = configuration?.customSettings?.top_p
            setTopP(tp ? parseFloat(tp) : undefined)

            const fp = configuration?.customSettings?.frequency_penalty
            setFrequencyPenalty(fp ? parseFloat(fp) : undefined)

            const pp = configuration?.customSettings?.presence_penalty
            setPresencePenalty(pp ? parseFloat(pp) : undefined)

            // UI
            setShowAddKeyForm(false)
            setNewKeyName('')
            setNewKeyValue('')
            setNewKeyWeight(1)
            setActiveTab('general')
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [open, providerName, providerConfigId])

    // Copy Handler
    const handleCopy = useCallback((modelName: string) => {
        copy(modelName)
        toast.success(`Copied "${modelName}" to clipboard`)
    }, [copy])

    // API Key Management Handlers
    const handleAddKey = async () => {
        if (!newKeyName.trim() || !newKeyValue.trim()) {
            toast.error('Please fill in all API key fields')
            return
        }

        try {
            let configId = providerConfigId
            const isInitialSetup = !configId

            // If provider is not configured yet, configure it first with the API key
            if (isInitialSetup) {
                const modelsToUse = selectedModels.size > 0
                    ? Array.from(selectedModels)
                    : (catalog?.models?.[0]?.name ? [catalog.models[0].name] : [])

                const customSettings: Record<string, string> = {
                    max_tokens: maxTokens.toString(),
                }
                if (isDefaultProvider) customSettings.default = 'true'
                if (defaultModel) customSettings.default_alias = defaultModel

                const configureResult = await configureProviderMutation.mutateAsync({
                    providerName: providerName!,
                    apiKey: newKeyValue.trim(),
                    enabledModels: modelsToUse,
                    customBaseUrl: customBaseUrl.trim() || catalog?.baseUrl || undefined,
                    customSettings,
                })

                configId = configureResult?.provider?.configuration?.id

                if (!configId) {
                    throw new Error('Failed to get provider configuration ID after setup')
                }
            }

            if (!configId) throw new Error('Provider configuration ID is missing')

            await addKeyMutation.mutateAsync({
                providerConfigId: configId,
                keyName: newKeyName.trim(),
                apiKey: newKeyValue.trim(),
                weight: newKeyWeight,
            })

            await queryClient.invalidateQueries({ queryKey: providerKeys.all })

            toast.success(`API key "${newKeyName}" added successfully`)
            setShowAddKeyForm(false)
            setNewKeyName('')
            setNewKeyValue('')
            setNewKeyWeight(1)
        } catch (error) {
            console.error('[AddKey] Error:', error)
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

        if (!providerName) return

        if (!providerConfigId) {
            toast.error('Please add at least one API key to configure this provider')
            return
        }

        if (selectedModels.size === 0) {
            toast.error('Please select at least one model')
            return
        }

        if (!customBaseUrl.trim()) {
            toast.error('Base URL is required')
            return
        }

        // Build custom settings
        const customSettings: Record<string, string> = {
            max_tokens: maxTokens.toString(),
        }

        if (isDefaultProvider) customSettings.default = 'true'
        if (defaultModel) customSettings.default_alias = defaultModel

        if (temperature !== undefined) customSettings.temperature = temperature.toString()
        if (topP !== undefined) customSettings.top_p = topP.toString()
        if (frequencyPenalty !== undefined) customSettings.frequency_penalty = frequencyPenalty.toString()
        if (presencePenalty !== undefined) customSettings.presence_penalty = presencePenalty.toString()

        const params: ConfigureProviderParams = {
            providerName,
            apiKey: undefined, // API keys are managed separately
            enabledModels: Array.from(selectedModels),
            customBaseUrl: customBaseUrl.trim() || undefined,
            customSettings,
        }

        try {
            await configureProviderMutation.mutateAsync(params)
            // Also refresh gateway models so the agent form model selector picks up new models
            await queryClient.invalidateQueries({ queryKey: ['gateway-models'] })
            toast.success(`${catalog?.displayName || providerName} settings updated successfully`)
            onOpenChange(false)
        } catch (error) {
            toast.error(`Failed to update provider: ${error instanceof Error ? error.message : 'Unknown error'}`)
        }
    }

    const toggleModel = (modelName: string) => {
        const newSet = new Set(selectedModels)
        if (newSet.has(modelName)) {
            newSet.delete(modelName)
            if (defaultModel === modelName) setDefaultModel('')
        } else {
            newSet.add(modelName)
            if (newSet.size === 1) setDefaultModel(modelName)
        }
        setSelectedModels(newSet)
    }

    const selectAllModels = () => {
        if (catalog?.models) {
            const allModels = new Set(catalog.models.map(m => m.name))
            setSelectedModels(allModels)
            if (!defaultModel && allModels.size > 0) {
                setDefaultModel(Array.from(allModels)[0])
            }
        }
    }

    const deselectAllModels = () => {
        setSelectedModels(new Set())
        setDefaultModel('')
    }

    return (
        <>
            <Sheet open={open} onOpenChange={onOpenChange}>
                <SheetContent className="bg-brand-main-900 border-l-brand-main-500 w-full sm:max-w-2xl  scrollbar-macos flex flex-col">
                    <SheetHeader className="flex items-center space-x-2.5">
                        <SheetTitle className="text-white text-base font-semibold flex items-center gap-2">
                            <ProviderDisplay providerName={providerName || ''} isActive={true} />
                            <span>Configure {catalog?.displayName || providerName}</span>
                        </SheetTitle>
                        <SheetDescription className="text-white/60 mt-1 text-xs">
                            Manage API keys, models, and global parameters.
                        </SheetDescription>
                    </SheetHeader>

                    {isLoadingProvider ? (
                        <div className="flex-1 flex items-center justify-center">
                            <div className="text-white/60">Loading provider details...</div>
                        </div>
                    ) : (
                        <form onSubmit={handleSubmit} className="flex-1 flex flex-col min-h-0">
                            <Tabs value={activeTab} onValueChange={setActiveTab} className="flex-1 flex flex-col min-h-0">
                                <TabsList className="mt-2 ml-4 w-fit bg-brand-main-800/50 border border-brand-main-600 rounded p-1 h-auto gap-1">
                                        <TabsTrigger
                                            value="general"
                                            className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1 px-3"
                                        >
                                            General
                                        </TabsTrigger>
                                        <TabsTrigger
                                            value="parameters"
                                            className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1 px-3"
                                        >
                                            Parameters
                                        </TabsTrigger>
                                        <TabsTrigger
                                            value="models"
                                            className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1 px-3"
                                        >
                                            Models
                                        </TabsTrigger>
                                    </TabsList>

                                <div className="flex-1 overflow-y-auto scrollbar-macos pb-10 px-4">
                                    <TabsContent value="general" className="space-y-6 mt-0 h-full">
                                        {/* API Keys Section */}
                                        <div className="space-y-2">
                                            <div className="flex items-center justify-between">
                                                <Label className="text-white font-medium">API Keys</Label>
                                                <Button
                                                    type="button"
                                                    variant="ghost"
                                                    size="sm"
                                                    onClick={() => setShowAddKeyForm(!showAddKeyForm)}
                                                    className="text-blue-400 hover:text-blue-300 hover:bg-blue-500/10 h-8"
                                                >
                                                    <Iconify.Icon icon={showAddKeyForm ? "heroicons:x-mark" : "heroicons:plus"} className="size-4 mr-1" />
                                                    {showAddKeyForm ? 'Cancel' : 'Add Key'}
                                                </Button>
                                            </div>

                                            {showAddKeyForm && (
                                                <div className="border border-brand-main-500 rounded-md p-4 space-y-3 bg-brand-main-800/50 animate-in slide-in-from-top-2 duration-200">
                                                    <div className="space-y-2">
                                                        <Label htmlFor="newKeyName" className="text-white text-xs">Key Name</Label>
                                                        <Input
                                                            id="newKeyName"
                                                            value={newKeyName}
                                                            onChange={(e) => setNewKeyName(e.target.value)}
                                                            placeholder="e.g., Production Key"
                                                            className="bg-brand-main-700 border-brand-main-500 text-white h-8 text-sm"
                                                            required
                                                        />
                                                    </div>
                                                    <div className="space-y-2">
                                                        <Label htmlFor="newKeyValue" className="text-white text-xs">API Key</Label>
                                                        <Input
                                                            id="newKeyValue"
                                                            type="password"
                                                            value={newKeyValue}
                                                            onChange={(e) => setNewKeyValue(e.target.value)}
                                                            placeholder="sk-..."
                                                            className="bg-brand-main-700 border-brand-main-500 text-white h-8 text-sm"
                                                            required
                                                        />
                                                    </div>
                                                    <div className="space-y-2">
                                                        <Label htmlFor="newKeyWeight" className="text-white text-xs">Weight</Label>
                                                        <div className="flex items-center gap-3">
                                                            <Input
                                                                id="newKeyWeight"
                                                                type="number"
                                                                min="1"
                                                                value={newKeyWeight}
                                                                onChange={(e) => setNewKeyWeight(parseInt(e.target.value) || 1)}
                                                                className="bg-brand-main-700 border-brand-main-500 text-white h-8 text-sm w-20"
                                                            />
                                                            <span className="text-xs text-white/40">Higher weight = more traffic</span>
                                                        </div>
                                                    </div>
                                                    <Button
                                                        type="button"
                                                        onClick={handleAddKey}
                                                        size="sm"
                                                        disabled={addKeyMutation.isPending}
                                                        className="w-full mt-2"
                                                    >
                                                        {addKeyMutation.isPending ? 'Adding...' : 'Add API Key'}
                                                    </Button>
                                                </div>
                                            )}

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
                                                    <div className="text-center text-white/40 py-6 border border-dashed border-brand-main-600 rounded-md bg-brand-main-800/20">
                                                        No API keys configured
                                                    </div>
                                                )}
                                            </div>
                                        </div>

                                        {/* Base URL */}
                                        <div className="space-y-2">
                                            <Label htmlFor="baseUrl" className="text-white">
                                                Base URL <span className="text-red-400">*</span>
                                            </Label>
                                            <Input
                                                id="baseUrl"
                                                type="url"
                                                value={customBaseUrl}
                                                onChange={(e) => setCustomBaseUrl(e.target.value)}
                                                placeholder={catalog?.baseUrl || 'https://api.example.com/v1'}
                                                className="bg-brand-main-700 border-brand-main-500 text-white placeholder:text-white/30"
                                                required
                                            />
                                            <p className="text-xs text-white/40">
                                                Default: {catalog?.baseUrl}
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
                                                        All
                                                    </button>
                                                    <span className="text-white/30">|</span>
                                                    <button
                                                        type="button"
                                                        onClick={deselectAllModels}
                                                        className="text-xs text-blue-400 hover:text-blue-300 transition-colors"
                                                    >
                                                        None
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
                                                                Discover
                                                            </button>
                                                        </>
                                                    )}
                                                </div>
                                            </div>

                                            {/* Search Bar */}
                                            <div className="relative">
                                                <InputWithIcon
                                                    type="text"
                                                    placeholder="Search models..."
                                                    value={modelSearchQuery}
                                                    onChange={(e) => setModelSearchQuery(e.target.value)}
                                                    icon={<Iconify.Icon icon="heroicons:magnifying-glass" className="size-4 text-white/40" />}
                                                    iconPosition="left"
                                                    containerClassName="h-9 bg-brand-main-700"
                                                    className="text-sm"
                                                />
                                                {modelSearchQuery && (
                                                    <button
                                                        type="button"
                                                        onClick={() => setModelSearchQuery('')}
                                                        className="absolute right-3 top-1/2 -translate-y-1/2 text-white/40 hover:text-white/60 transition-colors z-10"
                                                    >
                                                        <Iconify.Icon icon="heroicons:x-mark" className="size-4" />
                                                    </button>
                                                )}
                                            </div>

                                            <div className="border border-brand-main-500 rounded-md p-1 space-y-1 max-h-60 min-h-60 overflow-y-auto bg-brand-main-800/30 scrollbar-macos">
                                                {/* Catalog Models */}
                                                {filteredCatalogModels.map((model) => (
                                                    <div
                                                        key={`catalog-${model.name}`}
                                                        onClick={() => toggleModel(model.name)}
                                                        className={cn(
                                                            'group/model w-full flex items-start gap-3 p-2 rounded-sm transition-all text-left cursor-pointer select-none',
                                                            selectedModels?.has(model.name)
                                                                ? 'bg-brand-secondary-500/10 border border-brand-secondary-500/30'
                                                                : 'hover:bg-brand-main-700 border border-transparent'
                                                        )}
                                                    >
                                                        <div className="flex items-center justify-center mt-0.5 pointer-events-none">
                                                            <div className={cn(
                                                                "size-4 rounded border-2 flex items-center justify-center transition-colors",
                                                                selectedModels?.has(model.name)
                                                                    ? "bg-brand-secondary-500 border-brand-secondary-500"
                                                                    : "border-brand-main-400"
                                                            )}>
                                                                {selectedModels?.has(model.name) && (
                                                                    <svg className="size-3 text-white" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="2">
                                                                        <polyline points="2,6 5,9 10,3" />
                                                                    </svg>
                                                                )}
                                                            </div>
                                                        </div>
                                                        <div className="flex-1 min-w-0 pointer-events-none">
                                                            <div className="flex items-center gap-1.5">
                                                                <div className="text-white font-medium text-sm truncate">
                                                                    {model.displayName}
                                                                </div>

                                                                {model.status && model.status !== 'stable' && (
                                                                    <span className={cn(
                                                                        "text-[9px] px-1.5 py-0.5 rounded uppercase tracking-wider font-medium",
                                                                        model.status === 'deprecated' ? "bg-red-500/20 text-red-400" :
                                                                            model.status === 'beta' ? "bg-yellow-500/20 text-yellow-400" :
                                                                                model.status === 'preview' ? "bg-blue-500/20 text-blue-400" :
                                                                                    "bg-white/10 text-white/60"
                                                                    )}>
                                                                        {model.status}
                                                                    </span>
                                                                )}
                                                                <button
                                                                    type="button"
                                                                    onClick={(e) => {
                                                                        e.stopPropagation()
                                                                        handleCopy(model.name)
                                                                    }}
                                                                    className="invisible group-hover/model:visible p-1 hover:bg-white/20 rounded flex-shrink-0 transition-all pointer-events-auto"
                                                                    title="Copy model name"
                                                                >
                                                                    <Iconify.Icon icon="heroicons:clipboard-document" className="size-3.5 text-white/70 hover:text-white" />
                                                                </button>
                                                            </div>
                                                            <div className="flex items-center justify-between gap-2">
                                                                <p className="text-xs text-white/40 truncate font-mono">
                                                                    {model.name}
                                                                </p>
                                                                {model.maxTokens && (
                                                                    <span className="text-[10px] text-white/30 whitespace-nowrap">
                                                                        {model.maxTokens.toLocaleString()} ctx
                                                                    </span>
                                                                )}
                                                            </div>
                                                        </div>
                                                    </div>
                                                ))}

                                                {/* Custom Models */}
                                                {filteredCustomModels.length > 0 && filteredCustomModels.map((model) => (
                                                    <div
                                                        key={`custom-${model.modelName}`}
                                                        onClick={() => toggleModel(model.modelName)}
                                                        className={cn(
                                                            'group/model w-full flex items-start gap-3 p-2 rounded-sm transition-all text-left cursor-pointer select-none',
                                                            selectedModels?.has(model.modelName)
                                                                ? 'bg-green-600/10 border border-green-500/30'
                                                                : 'hover:bg-brand-main-700 border border-transparent'
                                                        )}
                                                    >
                                                        <div className="flex items-center justify-center mt-0.5 pointer-events-none">
                                                            <div className={cn(
                                                                "size-4 rounded border-2 flex items-center justify-center transition-colors",
                                                                selectedModels?.has(model.modelName)
                                                                    ? "bg-green-600 border-green-600"
                                                                    : "border-brand-main-400"
                                                            )}>
                                                                {selectedModels?.has(model.modelName) && (
                                                                    <svg className="size-3 text-white" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="2">
                                                                        <polyline points="2,6 5,9 10,3" />
                                                                    </svg>
                                                                )}
                                                            </div>
                                                        </div>
                                                        <div className="flex-1 min-w-0 pointer-events-none">
                                                            <div className="text-white font-medium text-sm flex items-center gap-1.5">
                                                                {model.displayName}
                                                                <span className="text-[9px] px-1 py-0 rounded bg-green-500/20 text-green-400 uppercase tracking-wider">Custom</span>
                                                                <button
                                                                    type="button"
                                                                    onClick={(e) => {
                                                                        e.stopPropagation()
                                                                        handleCopy(model.modelName)
                                                                    }}
                                                                    className="invisible group-hover/model:visible p-1 hover:bg-white/20 rounded flex-shrink-0 transition-all pointer-events-auto"
                                                                    title="Copy model name"
                                                                >
                                                                    <Iconify.Icon icon="heroicons:clipboard-document" className="size-3.5 text-white/70 hover:text-white" />
                                                                </button>
                                                            </div>
                                                            <p className="text-xs text-white/40 truncate font-mono">
                                                                {model.modelName}
                                                            </p>
                                                        </div>
                                                    </div>
                                                ))}

                                                {/* No Results Message */}
                                                {filteredCatalogModels.length === 0 && filteredCustomModels.length === 0 && (
                                                    <div className="flex flex-col min-h-52 items-center justify-center py-8 text-white/40">
                                                        <Iconify.Icon icon="heroicons:magnifying-glass" className="size-8 mb-2 opacity-50" />
                                                        <p className="text-sm">No models found</p>
                                                        {modelSearchQuery && (
                                                            <p className="text-xs mt-1">Try a different search term</p>
                                                        )}
                                                    </div>
                                                )}
                                            </div>
                                            <p className="text-xs text-white/40 text-right">
                                                {selectedModels.size} selected
                                            </p>
                                        </div>

                                        {/* Default Provider & Model */}
                                        <div className="p-4 rounded-md bg-brand-main-800/30 border border-brand-main-600/50 space-y-4">
                                            <div className="flex items-start gap-3">
                                                <Checkbox
                                                    id="isDefaultProvider"
                                                    checked={isDefaultProvider}
                                                    onCheckedChange={() => setIsDefaultProvider(!isDefaultProvider)}
                                                />
                                                <div>
                                                    <Label htmlFor="isDefaultProvider" className="text-white cursor-pointer font-medium">
                                                        Set as default provider
                                                    </Label>
                                                    <p className="text-xs text-white/50 mt-0.5">
                                                        Used when no specific provider is requested.
                                                    </p>
                                                </div>
                                            </div>

                                            {selectedModels.size > 0 && (
                                                <div className="space-y-2  border-t border-brand-main-600/30">
                                                    <Label htmlFor="defaultModel" className="text-white text-xs">
                                                        Default Model (Optional)
                                                    </Label>
                                                    <select
                                                        id="defaultModel"
                                                        value={defaultModel}
                                                        onChange={(e) => setDefaultModel(e.target.value)}
                                                        className="w-full bg-brand-main-700 border border-brand-main-500 text-white rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-blue-500"
                                                    >
                                                        <option value="">No default model</option>
                                                        {Array.from(selectedModels).map((modelName) => (
                                                            <option key={modelName} value={modelName}>
                                                                {modelName}
                                                            </option>
                                                        ))}
                                                    </select>
                                                </div>
                                            )}
                                        </div>
                                    </TabsContent>

                                    <TabsContent value="parameters" className="space-y-8 mt-0 h-full">
                                        <div className="p-4 rounded-md bg-blue-500/10 border border-blue-500/20 text-blue-200 text-sm">
                                            <div className="flex items-start gap-2">
                                                <Iconify.Icon icon="heroicons:information-circle" className="size-5 shrink-0 mt-0.5" />
                                                <p>These settings act as <strong>global defaults</strong> for this provider. They can be overridden by individual requests.</p>
                                            </div>
                                        </div>

                                        {/* Max Tokens */}
                                        <div className="space-y-4">
                                            <div className="flex items-center justify-between">
                                                <Label className="text-white">Max Tokens</Label>
                                                <span className="text-sm font-mono text-blue-400 bg-blue-400/10 px-2 py-0.5 rounded">
                                                    {maxTokens}
                                                </span>
                                            </div>
                                            <div className="space-y-1">
                                                <Slider
                                                    value={[maxTokens]}
                                                    min={1}
                                                    max={32000}
                                                    step={1}
                                                    onValueChange={([v]) => setMaxTokens(v)}
                                                    className="py-2"
                                                />
                                                <div className="flex justify-between text-xs text-white/30">
                                                    <span>1</span>
                                                    <span>32,000</span>
                                                </div>
                                            </div>
                                            <p className="text-xs text-white/50">
                                                Maximum number of tokens to generate.
                                            </p>
                                        </div>

                                        {/* Temperature */}
                                        <div className="space-y-4">
                                            <div className="flex items-center justify-between">
                                                <Label className="text-white">Temperature</Label>
                                                <div className="flex items-center gap-2">
                                                    {temperature !== undefined && (
                                                        <button
                                                            type="button"
                                                            onClick={() => setTemperature(undefined)}
                                                            className="text-xs text-white/30 hover:text-white/50"
                                                        >
                                                            Reset
                                                        </button>
                                                    )}
                                                    <span className={cn(
                                                        "text-sm font-mono px-2 py-0.5 rounded",
                                                        temperature !== undefined ? "text-blue-400 bg-blue-400/10" : "text-white/30 bg-white/5"
                                                    )}>
                                                        {temperature ?? 'Default'}
                                                    </span>
                                                </div>
                                            </div>
                                            <div className="space-y-1">
                                                <Slider
                                                    value={[temperature ?? 1]}
                                                    min={0}
                                                    max={2}
                                                    step={0.1}
                                                    onValueChange={([v]) => setTemperature(v)}
                                                    className={cn("py-2", temperature === undefined && "opacity-50")}
                                                />
                                                <div className="flex justify-between text-xs text-white/30">
                                                    <span>Precise (0)</span>
                                                    <span>Creative (2)</span>
                                                </div>
                                            </div>
                                        </div>

                                        {/* Top P */}
                                        <div className="space-y-4">
                                            <div className="flex items-center justify-between">
                                                <Label className="text-white">Top P</Label>
                                                <div className="flex items-center gap-2">
                                                    {topP !== undefined && (
                                                        <button
                                                            type="button"
                                                            onClick={() => setTopP(undefined)}
                                                            className="text-xs text-white/30 hover:text-white/50"
                                                        >
                                                            Reset
                                                        </button>
                                                    )}
                                                    <span className={cn(
                                                        "text-sm font-mono px-2 py-0.5 rounded",
                                                        topP !== undefined ? "text-blue-400 bg-blue-400/10" : "text-white/30 bg-white/5"
                                                    )}>
                                                        {topP ?? 'Default'}
                                                    </span>
                                                </div>
                                            </div>
                                            <div className="space-y-1">
                                                <Slider
                                                    value={[topP ?? 1]}
                                                    min={0}
                                                    max={1}
                                                    step={0.05}
                                                    onValueChange={([v]) => setTopP(v)}
                                                    className={cn("py-2", topP === undefined && "opacity-50")}
                                                />
                                                <div className="flex justify-between text-xs text-white/30">
                                                    <span>0</span>
                                                    <span>1</span>
                                                </div>
                                            </div>
                                        </div>

                                        {/* Frequency Penalty */}
                                        <div className="space-y-4">
                                            <div className="flex items-center justify-between">
                                                <Label className="text-white">Frequency Penalty</Label>
                                                <div className="flex items-center gap-2">
                                                    {frequencyPenalty !== undefined && (
                                                        <button
                                                            type="button"
                                                            onClick={() => setFrequencyPenalty(undefined)}
                                                            className="text-xs text-white/30 hover:text-white/50"
                                                        >
                                                            Reset
                                                        </button>
                                                    )}
                                                    <span className={cn(
                                                        "text-sm font-mono px-2 py-0.5 rounded",
                                                        frequencyPenalty !== undefined ? "text-blue-400 bg-blue-400/10" : "text-white/30 bg-white/5"
                                                    )}>
                                                        {frequencyPenalty ?? 'Default'}
                                                    </span>
                                                </div>
                                            </div>
                                            <div className="space-y-1">
                                                <Slider
                                                    value={[frequencyPenalty ?? 0]}
                                                    min={-2}
                                                    max={2}
                                                    step={0.1}
                                                    onValueChange={([v]) => setFrequencyPenalty(v)}
                                                    className={cn("py-2", frequencyPenalty === undefined && "opacity-50")}
                                                />
                                                <div className="flex justify-between text-xs text-white/30">
                                                    <span>Repetitive (-2)</span>
                                                    <span>Varied (2)</span>
                                                </div>
                                            </div>
                                        </div>

                                        {/* Presence Penalty */}
                                        <div className="space-y-4">
                                            <div className="flex items-center justify-between">
                                                <Label className="text-white">Presence Penalty</Label>
                                                <div className="flex items-center gap-2">
                                                    {presencePenalty !== undefined && (
                                                        <button
                                                            type="button"
                                                            onClick={() => setPresencePenalty(undefined)}
                                                            className="text-xs text-white/30 hover:text-white/50"
                                                        >
                                                            Reset
                                                        </button>
                                                    )}
                                                    <span className={cn(
                                                        "text-sm font-mono px-2 py-0.5 rounded",
                                                        presencePenalty !== undefined ? "text-blue-400 bg-blue-400/10" : "text-white/30 bg-white/5"
                                                    )}>
                                                        {presencePenalty ?? 'Default'}
                                                    </span>
                                                </div>
                                            </div>
                                            <div className="space-y-1">
                                                <Slider
                                                    value={[presencePenalty ?? 0]}
                                                    min={-2}
                                                    max={2}
                                                    step={0.1}
                                                    onValueChange={([v]) => setPresencePenalty(v)}
                                                    className={cn("py-2", presencePenalty === undefined && "opacity-50")}
                                                />
                                                <div className="flex justify-between text-xs text-white/30">
                                                    <span>Focused (-2)</span>
                                                    <span>New Topics (2)</span>
                                                </div>
                                            </div>
                                        </div>
                                    </TabsContent>
                                </div>
                            </Tabs>

                            <SheetFooter className="flex items-center justify-center px-6 py-2 mt-auto w-full">
                                <div className="flex items-center justify-end gap-2 w-full">
                                    <Button
                                        type="button"
                                        variant="outline"
                                        onClick={() => onOpenChange(false)}
                                        className="text-white w-1/2 hover:bg-brand-main-800"
                                    >
                                        Cancel
                                    </Button>
                                    <Button
                                        type="submit"
                                        className='w-1/2'
                                        disabled={configureProviderMutation.isPending || !providerConfigId || selectedModels.size === 0}
                                    >
                                        {configureProviderMutation.isPending ? (
                                            <>
                                                <Iconify.Icon icon="heroicons:arrow-path" className="size-4 animate-spin mr-2" />
                                                Saving...
                                            </>
                                        ) : (
                                            <>
                                                {/* <Iconify.Icon icon="heroicons:check" className="size-4 " /> */}
                                                Save Changes
                                            </>
                                        )}
                                    </Button>
                                </div>
                            </SheetFooter>
                        </form>
                    )}
                </SheetContent >
            </Sheet >

            {/* Model Discovery Dialog for Meta-Providers */}
            {
                isMetaProvider && providerName && (
                    <ModelDiscoveryDialog
                        open={discoveryDialogOpen}
                        onOpenChange={setDiscoveryDialogOpen}
                        providerName={providerName}
                        providerDisplayName={catalog?.displayName || providerName}
                        supportsDiscovery={supportsDiscovery}
                        customBaseUrl={customBaseUrl}
                    />
                )
            }
        </>
    )
}
