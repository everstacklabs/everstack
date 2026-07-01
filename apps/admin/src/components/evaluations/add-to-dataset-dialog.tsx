import { useState } from 'react'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import { useCreateDatasetItem, useDatasets } from '@/hooks/evaluations/use-datasets'
import type { JsonObject } from '@/server/datasets'

const {
    Label,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
    Sheet,
    SheetBody,
    SheetContent,
    SheetDescription,
    SheetHeader,
    SheetTitle,
} = ui

export type AddToDatasetPayload = {
    input: JsonObject
    expectedOutput?: JsonObject
    metadata?: JsonObject
    sourceTraceId?: string
    sourceObservationId?: string
}

type AddToDatasetDialogProps = {
    open: boolean
    onOpenChange: (open: boolean) => void
    payload: AddToDatasetPayload | null
    /** Short description of where the item comes from, e.g. "playground run". */
    sourceLabel?: string
}

function Preview({ title, value }: { title: string; value?: JsonObject }) {
    if (!value || Object.keys(value).length === 0) return null
    return (
        <div className="space-y-1">
            <span className="text-[10px] text-white/40 uppercase tracking-wide">{title}</span>
            <pre className="max-h-36 overflow-auto rounded border border-brand-main-600 bg-brand-main-900/60 p-2 text-[11px] text-zinc-300 whitespace-pre-wrap">
                {JSON.stringify(value, null, 2)}
            </pre>
        </div>
    )
}

/**
 * Shared "Add to dataset" flow used from the playground and from trace span
 * detail. Picks a dataset and creates one item, preserving trace lineage via
 * sourceTraceId / sourceObservationId when available.
 */
export function AddToDatasetDialog({ open, onOpenChange, payload, sourceLabel }: AddToDatasetDialogProps) {
    const { data: datasets, isLoading } = useDatasets()
    const createItem = useCreateDatasetItem()
    const [datasetId, setDatasetId] = useState('')

    const submit = async () => {
        if (!payload || !datasetId) return
        try {
            await createItem.mutateAsync({
                datasetId,
                input: payload.input,
                expectedOutput: payload.expectedOutput,
                metadata: payload.metadata,
                sourceTraceId: payload.sourceTraceId,
                sourceObservationId: payload.sourceObservationId,
            })
            toast.success('Added to dataset')
            onOpenChange(false)
        } catch (err) {
            toast.error((err as Error)?.message ?? 'Failed to add to dataset')
        }
    }

    return (
        <Sheet open={open} onOpenChange={onOpenChange}>
            <SheetContent side="right" className="min-w-[400px]">
                <SheetHeader>
                    <SheetTitle>Add to Dataset</SheetTitle>
                    <SheetDescription className="text-white/60 mt-1 text-xs">
                        Save this {sourceLabel ?? 'item'} as a dataset item for evaluation runs.
                    </SheetDescription>
                </SheetHeader>
                <SheetBody>
                    <div className="space-y-4">
                        <div className="space-y-2">
                            <Label className="text-white font-medium">Dataset</Label>
                            {!isLoading && (datasets?.length ?? 0) === 0 ? (
                                <p className="text-xs text-white/50">
                                    No datasets yet.{' '}
                                    <Link
                                        to="/evaluations/datasets"
                                        className="text-brand-secondary-300 hover:text-brand-secondary-200"
                                    >
                                        Create one first
                                    </Link>
                                    .
                                </p>
                            ) : (
                                <Select value={datasetId} onValueChange={setDatasetId}>
                                    <SelectTrigger className="h-8 bg-brand-main-900 border-brand-main-600 text-sm">
                                        <SelectValue placeholder={isLoading ? 'Loading…' : 'Pick a dataset'} />
                                    </SelectTrigger>
                                    <SelectContent className="bg-brand-main-900 border-brand-main-500">
                                        {(datasets ?? []).map((d: { id: string; name: string }) => (
                                            <SelectItem key={d.id} value={d.id} className="text-xs text-white/80">
                                                {d.name}
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            )}
                        </div>

                        <Preview title="Input" value={payload?.input} />
                        <Preview title="Expected output" value={payload?.expectedOutput} />

                        <div className="flex justify-end gap-3 mt-6 border-t border-brand-main-700/60 pt-4">
                            <Button variant="outline" onClick={() => onOpenChange(false)}>
                                Cancel
                            </Button>
                            <Button
                                onClick={() => void submit()}
                                disabled={!datasetId || createItem.isPending}
                            >
                                {createItem.isPending ? 'Adding...' : 'Add Item'}
                            </Button>
                        </div>
                    </div>
                </SheetBody>
            </SheetContent>
        </Sheet>
    )
}
