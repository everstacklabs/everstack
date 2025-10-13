import { useState, useEffect } from 'react'
import { ui } from '@everstack/ui'
import { Search, Plus, Loader2 } from 'lucide-react'
import { useSearchModels, useAddCustomModel, useCustomModels } from '../../hooks/use-model-discovery'
import { useDebounce } from '../../hooks/use-debounce'
import { InputWithIcon } from '@everstack/ui/components'

const { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, Button, Input, Label, Tabs, TabsContent, TabsList, TabsTrigger, Badge } = ui

interface ModelDiscoveryDialogProps {
    open: boolean
    onOpenChange: (open: boolean) => void
    providerName: string
    providerDisplayName: string
    supportsDiscovery: boolean
}

export function ModelDiscoveryDialog({
    open,
    onOpenChange,
    providerName,
    providerDisplayName,
    supportsDiscovery,
}: ModelDiscoveryDialogProps) {
    const [searchQuery, setSearchQuery] = useState('')
    const [manualModel, setManualModel] = useState({
        name: '',
        displayName: '',
        metadata: {} as Record<string, string>,
    })

    const debouncedSearch = useDebounce(searchQuery, 300)

    // Search for models if provider supports discovery
    const { data: searchResults, isLoading: isSearching, error: searchError } = useSearchModels(
        providerName,
        debouncedSearch,
        {
            enabled: supportsDiscovery && open,
        }
    )

    // Get existing custom models for this provider
    const { data: customModelsData } = useCustomModels(providerName)
    const existingModels = new Set(customModelsData?.models?.map(m => m.modelName) || [])

    // Mutation to add custom model
    const addModelMutation = useAddCustomModel()

    const handleAddDiscoveredModel = async (model: any) => {
        await addModelMutation.mutateAsync({
            providerName,
            modelName: model.name,
            displayName: model.displayName,
            modelMetadata: model.metadata || {},
            source: 'discovered',
        })
    }

    const handleAddManualModel = async () => {
        if (!manualModel.name || !manualModel.displayName) {
            return
        }

        await addModelMutation.mutateAsync({
            providerName,
            modelName: manualModel.name,
            displayName: manualModel.displayName,
            modelMetadata: manualModel.metadata,
            source: 'manual',
        })

        // Reset form
        setManualModel({ name: '', displayName: '', metadata: {} })
    }

    useEffect(() => {
        if (!open) {
            setSearchQuery('')
            setManualModel({ name: '', displayName: '', metadata: {} })
        }
    }, [open])

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-w-4xl max-h-[80vh] overflow-hidden flex flex-col bg-brand-main-900 border-brand-main-500">
                <DialogHeader>
                    <DialogTitle>Discover Models - {providerDisplayName}</DialogTitle>
                    <DialogDescription>
                        Search for available models or manually add a custom model
                    </DialogDescription>
                </DialogHeader>

                <Tabs defaultValue={supportsDiscovery ? "search" : "manual"} className="flex-1 flex flex-col overflow-hidden">
                    <TabsList className="grid w-full" style={{ gridTemplateColumns: supportsDiscovery ? '1fr 1fr' : '1fr' }}>
                        {supportsDiscovery && <TabsTrigger value="search">Search Models</TabsTrigger>}
                        <TabsTrigger value="manual">Manual Entry</TabsTrigger>
                    </TabsList>

                    {supportsDiscovery && (
                        <TabsContent value="search" className="flex-1 overflow-auto mt-4 space-y-4">
                            <div className="relative">
                                <InputWithIcon
                                    placeholder="Search models..."
                                    value={searchQuery}
                                    icon={<Search className="text-white/50 size-4" />}
                                    onChange={(e) => setSearchQuery(e.target.value)}
                                />
                            </div>

                            {isSearching && (
                                <div className="flex items-center justify-center py-8">
                                    <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" />
                                </div>
                            )}

                            {searchError && (
                                <div className="bg-red-500/10 border border-red-500/50 rounded-lg p-4 my-4">
                                    <div className="flex items-start gap-3">
                                        <div className="text-red-400 mt-0.5 text-xl">⚠️</div>
                                        <div className="flex-1">
                                            <h4 className="text-sm font-semibold text-red-400 mb-1">
                                                {providerName === 'ollama' ? 'Ollama Not Running' : 'Connection Error'}
                                            </h4>
                                            <p className="text-sm text-red-300/90">{searchError.message}</p>
                                            {providerName === 'ollama' && searchError.message.toLowerCase().includes('connect') && (
                                                <div className="mt-3 pt-3 border-t border-red-500/30">
                                                    <p className="text-sm text-red-200/90 mb-2">To fix this:</p>
                                                    <div className="flex items-center gap-2 text-sm">
                                                        <span className="text-red-200/70">1. Start Ollama:</span>
                                                        <code className="bg-black/40 text-red-100 px-2 py-1 rounded font-mono text-xs">ollama serve</code>
                                                    </div>
                                                    <div className="flex items-center gap-2 text-sm mt-1">
                                                        <span className="text-red-200/70">2. Or install from:</span>
                                                        <a
                                                            href="https://ollama.ai"
                                                            target="_blank"
                                                            rel="noopener noreferrer"
                                                            className="text-red-300 hover:text-red-200 underline"
                                                        >
                                                            ollama.ai
                                                        </a>
                                                    </div>
                                                </div>
                                            )}
                                        </div>
                                    </div>
                                </div>
                            )}

                            {!isSearching && !searchError && searchResults?.models && searchResults.models.length === 0 && (
                                <div className="text-center py-8 text-muted-foreground">
                                    No models found. Try a different search query.
                                </div>
                            )}

                            <div className="space-y-2 overflow-y-auto max-h-96 scrollbar-macos">
                                {searchResults?.models?.map((model) => {
                                    const isAdded = existingModels.has(model.name)

                                    return (
                                        <div
                                            key={model.id}
                                            className="flex items-center justify-between p-3 rounded-lg border border-brand-main-600 transition-colors"
                                        >
                                            <div className="flex-1 min-w-0 flex items-center gap-3">
                                                <div className="flex-1 min-w-0">
                                                    <div className="flex items-center gap-2 mb-1 max-w-full">
                                                        <h4 className="text-sm font-medium truncate ellipses">{model.displayName}</h4>
                                                        {model.capabilities && model.capabilities.length > 0 && (
                                                            <div className="flex gap-1">
                                                                {model.capabilities.slice(0, 3).map((cap) => (
                                                                    <Badge key={cap} variant="outline" className="text-xs cursor-pointer">
                                                                        {cap}
                                                                    </Badge>
                                                                ))}
                                                            </div>
                                                        )}
                                                    </div>
                                                    <div className="flex items-center gap-2 text-xs text-muted-foreground">
                                                        <span className="truncate">{model.name}</span>
                                                        <span>•</span>
                                                        <span className="capitalize">{model.provider}</span>
                                                    </div>
                                                </div>
                                            </div>
                                            <Button
                                                size="sm"
                                                variant={isAdded ? "secondary" : "default"}
                                                disabled={isAdded || addModelMutation.isPending}
                                                onClick={() => handleAddDiscoveredModel(model)}
                                                className="ml-3"
                                            >
                                                {isAdded ? 'Added' : <><Plus className="h-4 w-4 mr-1" /> Add</>}
                                            </Button>
                                        </div>
                                    )
                                })}
                            </div>
                        </TabsContent>
                    )}

                    <TabsContent value="manual" className="mt-4 space-y-4">
                        <div className="space-y-4">
                            <div className="space-y-2">
                                <Label htmlFor="model-name">Model Name *</Label>
                                <Input
                                    id="model-name"
                                    placeholder="e.g., llama2:13b"
                                    value={manualModel.name}
                                    onChange={(e) => setManualModel({ ...manualModel, name: e.target.value })}
                                />
                                <p className="text-xs text-muted-foreground">
                                    The exact model identifier as used in API calls
                                </p>
                            </div>

                            <div className="space-y-2">
                                <Label htmlFor="display-name">Display Name *</Label>
                                <Input
                                    id="display-name"
                                    placeholder="e.g., Llama 2 13B"
                                    value={manualModel.displayName}
                                    onChange={(e) => setManualModel({ ...manualModel, displayName: e.target.value })}
                                />
                                <p className="text-xs text-muted-foreground">
                                    A human-readable name for the model
                                </p>
                            </div>

                            <div className="flex justify-end gap-2 pt-4">
                                <Button variant="outline" onClick={() => onOpenChange(false)}>
                                    Cancel
                                </Button>
                                <Button
                                    onClick={handleAddManualModel}
                                    disabled={!manualModel.name || !manualModel.displayName || addModelMutation.isPending}
                                >
                                    {addModelMutation.isPending && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
                                    Add Model
                                </Button>
                            </div>
                        </div>
                    </TabsContent>
                </Tabs>
            </DialogContent>
        </Dialog>
    )
}

