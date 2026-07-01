import { useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { Shuffle, Trash2, Plus } from 'lucide-react'
import {
    listSemanticMappings,
    addSemanticMapping,
    deleteSemanticMapping,
} from '@/server/traces'
import type { SemanticMapping } from '@everstack/proto/everstack/traces/v1/traces_service_pb'

const {
    Dialog,
    DialogContent,
    DialogTitle,
    DialogDescription,
    Button,
    Input,
    Label,
    Select,
    SelectTrigger,
    SelectValue,
    SelectContent,
    SelectItem,
} = ui

export const SEMANTIC_MAPPINGS_QUERY_KEY = ['trace-semantic-mappings'] as const

const EMPTY_MAPPINGS: SemanticMapping[] = []

// Typed fields a tenant attribute can be aliased into. Keep in sync with the
// backend validFields set.
const FIELDS: { value: string; label: string }[] = [
    { value: 'model', label: 'Model' },
    { value: 'provider', label: 'Provider' },
    { value: 'session', label: 'Session' },
    { value: 'user', label: 'User' },
    { value: 'cost', label: 'Cost' },
    { value: 'input', label: 'Input' },
    { value: 'output', label: 'Output' },
    { value: 'input_tokens', label: 'Input tokens' },
    { value: 'output_tokens', label: 'Output tokens' },
    { value: 'total_tokens', label: 'Total tokens' },
]

const fieldLabel = (v: string) => FIELDS.find((f) => f.value === v)?.label ?? v

const ATTR_KEY_PATTERN = /^[a-zA-Z0-9_.:/-]{1,128}$/

// SemanticMappingsManager lets a tenant alias its own span-attribute names into
// our typed fields, so a non-standard SDK's attributes populate the built-in
// columns without us editing the hardcoded semconv lists.
export function SemanticMappingsManager() {
    const queryClient = useQueryClient()
    const [open, setOpen] = useState(false)
    const [field, setField] = useState('model')
    const [attrKey, setAttrKey] = useState('')

    const { data: mappings = EMPTY_MAPPINGS } = useQuery({
        queryKey: SEMANTIC_MAPPINGS_QUERY_KEY,
        queryFn: () => listSemanticMappings(),
        staleTime: 60_000,
    })

    const byField = useMemo(() => {
        const m = new Map<string, string[]>()
        for (const map of mappings) {
            const arr = m.get(map.field) ?? []
            arr.push(map.attrKey)
            m.set(map.field, arr)
        }
        return m
    }, [mappings])

    const invalidate = () =>
        queryClient.invalidateQueries({ queryKey: SEMANTIC_MAPPINGS_QUERY_KEY })

    const add = useMutation({
        mutationFn: () => addSemanticMapping(field, attrKey.trim()),
        onSuccess: () => {
            invalidate()
            setAttrKey('')
        },
        onError: (e: unknown) =>
            toast.error(e instanceof Error ? e.message : 'Failed to add mapping'),
    })

    const remove = useMutation({
        mutationFn: (m: { field: string; attrKey: string }) =>
            deleteSemanticMapping(m.field, m.attrKey),
        onSuccess: invalidate,
        onError: (e: unknown) =>
            toast.error(e instanceof Error ? e.message : 'Failed to remove mapping'),
    })

    const keyValid = ATTR_KEY_PATTERN.test(attrKey)
    const canAdd = keyValid && attrKey.trim() !== ''

    return (
        <>
            <Button
                variant="outline"
                size="sm"
                className="h-7 gap-1.5 text-xs"
                onClick={() => setOpen(true)}
            >
                <Shuffle className="size-3.5" />
                Mappings
                {mappings.length > 0 && <span className="text-white/50">({mappings.length})</span>}
            </Button>

            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="max-w-lg">
                    <DialogTitle>Attribute mappings</DialogTitle>
                    <DialogDescription>
                        Map your own span-attribute names into the built-in fields, so traces from
                        a non-standard SDK populate the standard columns.
                    </DialogDescription>

                    <div className="flex flex-col gap-2 mt-2 max-h-72 overflow-auto">
                        {mappings.length === 0 ? (
                            <p className="text-xs text-white/40 py-2">No mappings yet. Add one below.</p>
                        ) : (
                            FIELDS.filter((f) => byField.has(f.value)).map((f) => (
                                <div key={f.value} className="flex flex-col gap-1">
                                    <span className="text-[11px] uppercase tracking-wide text-white/40">
                                        {f.label}
                                    </span>
                                    {(byField.get(f.value) ?? []).map((k) => (
                                        <div
                                            key={k}
                                            className="flex items-center justify-between gap-2 rounded-md border border-brand-main-600 bg-brand-main-800/60 px-3 py-1.5"
                                        >
                                            <span className="text-xs text-white/90 font-mono truncate">{k}</span>
                                            <Button
                                                variant="ghost"
                                                size="icon"
                                                className="size-7 shrink-0"
                                                disabled={remove.isPending}
                                                onClick={() => remove.mutate({ field: f.value, attrKey: k })}
                                            >
                                                <Trash2 className="size-3.5 text-white/50" />
                                            </Button>
                                        </div>
                                    ))}
                                </div>
                            ))
                        )}
                    </div>

                    <div className="mt-4 flex flex-col gap-3 border-t border-brand-main-600 pt-4">
                        <div className="grid grid-cols-2 gap-3">
                            <div className="flex flex-col gap-1">
                                <Label className="text-xs">Field</Label>
                                <Select value={field} onValueChange={setField}>
                                    <SelectTrigger className="h-8 text-xs bg-brand-main-900/60 border-brand-main-600 text-zinc-200">
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent className="bg-brand-main-900 border-brand-main-600 text-zinc-200">
                                        {FIELDS.map((f) => (
                                            <SelectItem key={f.value} value={f.value} className="text-xs">
                                                {f.label}
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            </div>
                            <div className="flex flex-col gap-1">
                                <Label className="text-xs">Attribute key</Label>
                                <Input
                                    value={attrKey}
                                    onChange={(e) => setAttrKey(e.target.value)}
                                    placeholder="my_app.model_id"
                                    className="h-8 text-xs"
                                />
                                {attrKey !== '' && !keyValid && (
                                    <span className="text-[11px] text-red-400">
                                        Letters, numbers, and . _ : / - only.
                                    </span>
                                )}
                            </div>
                        </div>
                        <Button
                            size="sm"
                            className="h-8 gap-1.5 self-start text-xs"
                            disabled={!canAdd || add.isPending}
                            onClick={() => canAdd && add.mutate()}
                        >
                            <Plus className="size-3.5" />
                            Add mapping
                        </Button>
                        <p className="text-[11px] text-white/30 leading-snug">
                            Maps to <span className="text-white/50">{fieldLabel(field)}</span>. Our
                            built-in keys keep priority; your key is used when none is present.
                        </p>
                    </div>
                </DialogContent>
            </Dialog>
        </>
    )
}
