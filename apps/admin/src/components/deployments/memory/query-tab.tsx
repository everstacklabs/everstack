import { useState } from 'react'
import { useCollections, useQueryCollection } from '@/hooks/deployments/use-memory'
import {
    Button,
    Input,
    Label,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { SkelRows } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ResultDetailSheet, SearchResultRow } from './query-playground'
import type { MemorySearchResult } from '@/server/memory'

export function QueryTab({ onCreate }: { onCreate: () => void }) {
    const { data: collections, isLoading: collectionsLoading } = useCollections()
    const [selectedCollection, setSelectedCollection] = useState('')
    const [query, setQuery] = useState('')
    const [topK, setTopK] = useState(5)
    const [minScore, setMinScore] = useState(0)
    const [selectedResult, setSelectedResult] = useState<MemorySearchResult | null>(null)

    const queryMutation = useQueryCollection()
    const results = queryMutation.data

    const handleSearch = () => {
        if (!query.trim() || !selectedCollection) return
        queryMutation.mutate({
            collectionName: selectedCollection,
            query: query.trim(),
            topK,
            minScore,
        })
    }

    if (collectionsLoading) {
        return <SkelRows count={3} label="Loading collections" lead="none" lines={1} flush className="es-rule-b" />
    }

    if (!collections || collections.length === 0) {
        return (
            <ListEmpty
                icon="lucide:search"
                title="No collections to query"
                action={<Button onClick={onCreate}>Create collection</Button>}
            >
                Create a collection and add documents first.
            </ListEmpty>
        )
    }

    return (
        <div className="space-y-4 overflow-y-auto px-4 py-3">
            {/* Collection Selector */}
            <div className="space-y-1.5 max-w-sm">
                <Label className="text-sm text-brand-main-200">Collection</Label>
                <Select value={selectedCollection} onValueChange={setSelectedCollection}>
                    <SelectTrigger className="bg-brand-main-700/50 border-brand-main-500 text-brand-main-50 w-full">
                        <SelectValue placeholder="Select a collection" />
                    </SelectTrigger>
                    <SelectContent>
                        {collections.map((c) => (
                            <SelectItem key={c.id || c.name} value={c.name}>
                                {c.name}
                            </SelectItem>
                        ))}
                    </SelectContent>
                </Select>
            </div>

            {!selectedCollection ? (
                <div className="flex flex-col items-center justify-center py-16 text-brand-main-300">
                    <Iconify.Icon icon="lucide:arrow-up" className="size-6 mb-2" />
                    <p className="text-sm">Select a collection to start querying</p>
                </div>
            ) : (
                <>
                    {/* Query Controls */}
                    <div className="flex items-end gap-3">
                        <div className="flex-1 space-y-1.5">
                            <Label className="text-sm text-brand-main-200">Search query</Label>
                            <Input
                                value={query}
                                onChange={(e) => setQuery(e.target.value)}
                                onKeyDown={(e) => e.key === 'Enter' && handleSearch()}
                                className="bg-brand-main-700/50 border-brand-main-500 text-brand-main-50"
                                placeholder="Enter a search query"
                            />
                        </div>
                        <div className="w-20 space-y-1.5">
                            <Label className="text-sm text-brand-main-200">Top K</Label>
                            <Input
                                type="number"
                                value={topK}
                                onChange={(e) => setTopK(Number(e.target.value))}
                                className="bg-brand-main-700/50 border-brand-main-500 text-brand-main-50"
                                min={1}
                                max={100}
                            />
                        </div>
                        <div className="w-24 space-y-1.5">
                            <Label className="text-sm text-brand-main-200">Min score</Label>
                            <Input
                                type="number"
                                step={0.05}
                                value={minScore}
                                onChange={(e) => setMinScore(Number(e.target.value))}
                                className="bg-brand-main-700/50 border-brand-main-500 text-brand-main-50"
                                min={0}
                                max={1}
                            />
                        </div>
                        <Button
                            variant="default"
                            onClick={handleSearch}
                            disabled={queryMutation.isPending || !query.trim()}
                        >
                            {queryMutation.isPending ? 'Searching...' : 'Search'}
                        </Button>
                    </div>

                    {/* Error */}
                    {queryMutation.isError && (
                        <div className="flex items-center gap-2 rounded-lg border border-danger-border bg-danger-surface/60 px-3 py-2 text-sm text-danger">
                            <Iconify.Icon icon="lucide:alert-triangle" className="size-4 shrink-0" />
                            {queryMutation.error.message}
                        </div>
                    )}

                    {/* Results */}
                    {results !== undefined && (
                        <div className="space-y-1">
                            <div className="mb-2 text-sm text-brand-main-300">
                                {results.length} result{results.length !== 1 ? 's' : ''} found
                            </div>
                            {results.length === 0 ? (
                                <div className="rounded-lg border border-brand-main-700 bg-brand-main-800/50 p-4 text-center text-sm text-brand-main-300">
                                    No results matched your query
                                </div>
                            ) : (
                                <div className="space-y-1">
                                    {results.map((r, i) => (
                                        <SearchResultRow
                                            key={`${r.documentId}-${r.chunkIndex}`}
                                            result={r}
                                            rank={i + 1}
                                            onClick={() => setSelectedResult(r)}
                                        />
                                    ))}
                                </div>
                            )}
                        </div>
                    )}
                </>
            )}

            <ResultDetailSheet
                result={selectedResult}
                open={selectedResult !== null}
                onClose={() => setSelectedResult(null)}
            />
        </div>
    )
}
