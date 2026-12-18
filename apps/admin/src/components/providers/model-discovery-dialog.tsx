import { ListEmpty } from '@/components/layout/shell/list-empty'
import { useState } from 'react'
import { ui } from '@everstack/ui'
import { SkelRows } from '@everstack/ui/rows'
import { RefreshCw, SearchX } from 'lucide-react'
import { useSearchModels, useAddCustomModel, useCustomModels } from '@/hooks/use-model-discovery'
import { useDebounce } from '@/hooks/use-debounce'
import { replayMask } from '@/lib/replay-privacy'
import { PageViews } from '@/components/layout/shell/page-views'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'

const { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, Button, Input, Label } = ui

interface ModelDiscoveryDialogProps {
    open: boolean
    onOpenChange: (open: boolean) => void
    providerName: string
    providerDisplayName: string
    supportsDiscovery: boolean
    customBaseUrl?: string
    useStoredKey?: boolean
    onAdded?: (modelName: string) => void
    catalogIds?: string[]
}

export function ModelDiscoveryDialog(props: ModelDiscoveryDialogProps) {
    return props.open ? <DiscoverModels {...props} /> : null
}

function DiscoverModels({
    onOpenChange,
    providerName,
    providerDisplayName,
    supportsDiscovery,
    customBaseUrl,
    useStoredKey = false,
    onAdded,
    catalogIds = [],
}: ModelDiscoveryDialogProps) {
    const [view, setView] = useState<'search' | 'manual'>(supportsDiscovery ? 'search' : 'manual')
    const [query, setQuery] = useState('')
    const [id, setId] = useState('')
    const [label, setLabel] = useState('')
    const search = useDebounce(query, 300)
    const results = useSearchModels(providerName, search, {
        enabled: view === 'search' && supportsDiscovery,
        useProviderApiKey: useStoredKey,
        customBaseUrl,
    })
    const custom = useCustomModels(providerName)
    const add = useAddCustomModel()
    const existing = new Set([...catalogIds, ...(custom.data?.models.map((m) => m.modelName) ?? [])])
    const manualId = id.trim()
    const duplicate = existing.has(manualId)
    const choose = (modelName: string, displayName: string, metadata?: Record<string, string>) => {
        if (!modelName || add.isPending || existing.has(modelName)) return
        add.mutate(
            {
                providerName,
                modelName,
                displayName: displayName || modelName,
                modelMetadata: metadata ?? {},
                source: view === 'manual' ? 'manual' : 'discovered',
            },
            {
                onSuccess: () => {
                    onAdded?.(modelName)
                    onOpenChange(false)
                },
            },
        )
    }
    const muted = 'text-xs leading-5 text-brand-main-300'
    const button = onAdded ? 'Add and select' : 'Add model'
    return (
        <Dialog
            open
            onOpenChange={(open) => {
                if (!add.isPending) onOpenChange(open)
            }}
        >
            <DialogContent className="flex max-h-[85dvh] flex-col gap-4 overflow-hidden sm:max-w-xl" {...replayMask}>
                <DialogHeader>
                    <DialogTitle>Add a model to {providerDisplayName}</DialogTitle>
                    <DialogDescription>
                        Adding a model saves it in the catalog immediately. Save the provider settings to enable it.
                    </DialogDescription>
                </DialogHeader>
                {supportsDiscovery && (
                    <PageViews<'search' | 'manual'>
                        label="Find models"
                        value={view}
                        onChange={setView}
                        tabs={[
                            { key: 'search', label: 'Discover' },
                            { key: 'manual', label: 'Enter model ID' },
                        ]}
                    />
                )}
                {view === 'search' ? (
                    <>
                        <div className="flex items-center gap-2">
                            <Input
                                type="search"
                                aria-label="Search provider models"
                                placeholder="Search provider models…"
                                value={query}
                                onChange={(event) => setQuery(event.target.value)}
                            />
                            <QuietIconButton
                                label="Refresh models"
                                disabled={results.isFetching}
                                icon={<RefreshCw className="size-4" />}
                                onClick={() => void results.refetch()}
                            />
                        </div>
                        {results.isError && (
                            <p className={muted} role="alert">
                                Could not reach {providerDisplayName}. Check the endpoint and credentials, or enter the
                                model ID manually.
                            </p>
                        )}
                        {results.data?.warning && (
                            <p className={muted}>
                                {providerName === 'ollama' && results.data.warning.toLowerCase().includes('connect')
                                    ? 'Local Ollama is unavailable. Showing cloud models.'
                                    : results.data.warning}
                            </p>
                        )}
                        <div className="min-h-0 overflow-y-auto">
                            {results.isLoading && <SkelRows label="Looking up models" count={3} lines={2} />}
                            {results.isSuccess && !results.data.models.length && (
                                <ListEmpty compact icon={SearchX} title="No matching models">
                                    Try another name or enter a model ID.
                                </ListEmpty>
                            )}
                            {results.data?.models.map((model) => {
                                const saved = existing.has(model.name)
                                const meta = [
                                    model.metadata.badge,
                                    model.metadata.parameter_size,
                                    ...model.capabilities.slice(0, 2),
                                ]
                                    .filter(Boolean)
                                    .join(' · ')
                                return (
                                    <div
                                        key={model.name}
                                        className="es-rule-b flex items-center justify-between gap-3 py-3"
                                    >
                                        <div className="min-w-0">
                                            <p className="truncate text-sm font-medium text-brand-main-50">
                                                {model.displayName || model.name}
                                            </p>
                                            <p className="break-all font-mono text-xs text-brand-main-300">
                                                {model.name}
                                            </p>
                                            {meta && <p className={muted}>{meta}</p>}
                                            {model.metadata.source === 'cloud-available' && (
                                                <p className={muted}>
                                                    To run locally, use <code>ollama pull {model.name}</code>.
                                                </p>
                                            )}
                                        </div>
                                        <Button
                                            size="sm"
                                            variant="outline"
                                            disabled={saved || add.isPending || search !== query}
                                            onClick={() => choose(model.name, model.displayName, model.metadata)}
                                        >
                                            {saved ? 'In catalog' : button}
                                        </Button>
                                    </div>
                                )
                            })}
                        </div>
                    </>
                ) : (
                    <form
                        className="grid gap-4 overflow-y-auto"
                        onSubmit={(e) => {
                            e.preventDefault()
                            if (manualId.toLowerCase() !== 'config') choose(manualId, label.trim())
                        }}
                    >
                        <Label className="grid gap-2">
                            Model ID
                            <Input
                                value={id}
                                placeholder="Exact ID used in API requests"
                                required
                                onChange={(e) => setId(e.target.value)}
                            />
                        </Label>
                        {duplicate && (
                            <p className={muted}>This model is already in the catalog. Select it from Models.</p>
                        )}
                        {manualId.toLowerCase() === 'config' && (
                            <p className={muted}>This ID is reserved for configuration.</p>
                        )}
                        <Label className="grid gap-2">
                            Display name (optional)
                            <Input
                                value={label}
                                placeholder="Use the model ID"
                                onChange={(e) => setLabel(e.target.value)}
                            />
                        </Label>
                        <div className="flex justify-end gap-2">
                            <Button
                                type="button"
                                variant="outline"
                                disabled={add.isPending}
                                onClick={() => onOpenChange(false)}
                            >
                                Cancel
                            </Button>
                            <Button
                                type="submit"
                                disabled={
                                    !manualId || duplicate || manualId.toLowerCase() === 'config' || add.isPending
                                }
                            >
                                {add.isPending ? 'Adding…' : button}
                            </Button>
                        </div>
                    </form>
                )}
            </DialogContent>
        </Dialog>
    )
}
