import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { Settings2, Trash2, Plus } from 'lucide-react'
import {
    listCustomColumns,
    upsertCustomColumn,
    deleteCustomColumn,
    type CustomColumnInput,
} from '@/server/traces'
import type { CustomColumnDef } from '@everstack/proto/everstack/traces/v1/traces_service_pb'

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

const SELECT_TRIGGER_CLASS = 'h-8 text-xs bg-brand-main-900/60 border-brand-main-600 text-zinc-200'
const SELECT_CONTENT_CLASS = 'bg-brand-main-900 border-brand-main-600 text-zinc-200'

export const CUSTOM_COLUMNS_QUERY_KEY = ['trace-custom-columns'] as const

const EMPTY_COLUMNS: CustomColumnDef[] = []

const VALUE_TYPES = ['string', 'number', 'bool', 'date'] as const

const SOURCES = [
    { value: 'metadata_path', label: 'Metadata field', refLabel: 'Metadata field', refHint: 'customer_tier' },
    { value: 'attribute_path', label: 'Span attribute', refLabel: 'Attribute key', refHint: 'gen_ai.request.model' },
    { value: 'score_name', label: 'Score', refLabel: 'Score name', refHint: 'helpfulness' },
] as const

const KEY_PATTERN = /^[a-zA-Z0-9_]{1,64}$/

// CustomColumnManager lets a tenant define which trace dimensions show as
// columns. v1 sources values from a per-call metadata field, so the trace
// structure is the user's, not only ours.
export function CustomColumnManager() {
    const queryClient = useQueryClient()
    const { data: columns = EMPTY_COLUMNS } = useQuery({
        queryKey: CUSTOM_COLUMNS_QUERY_KEY,
        queryFn: () => listCustomColumns(),
        staleTime: 60_000,
    })
    const [open, setOpen] = useState(false)
    const [key, setKey] = useState('')
    const [label, setLabel] = useState('')
    const [valueType, setValueType] = useState<string>('string')
    const [source, setSource] = useState<string>('metadata_path')
    const [sourceRef, setSourceRef] = useState('')

    const sourceMeta = SOURCES.find((s) => s.value === source) ?? SOURCES[0]

    const invalidate = () =>
        queryClient.invalidateQueries({ queryKey: CUSTOM_COLUMNS_QUERY_KEY })

    const upsert = useMutation({
        mutationFn: (input: CustomColumnInput) => upsertCustomColumn(input),
        onSuccess: () => {
            invalidate()
            setKey('')
            setLabel('')
            setSourceRef('')
            setValueType('string')
            setSource('metadata_path')
        },
        onError: (e: unknown) =>
            toast.error(e instanceof Error ? e.message : 'Failed to add column'),
    })

    const remove = useMutation({
        mutationFn: (k: string) => deleteCustomColumn(k),
        onSuccess: invalidate,
        onError: (e: unknown) =>
            toast.error(e instanceof Error ? e.message : 'Failed to remove column'),
    })

    const keyValid = KEY_PATTERN.test(key)
    const canAdd = keyValid && label.trim() !== '' && sourceRef.trim() !== ''

    const onAdd = () => {
        if (!canAdd) return
        upsert.mutate({
            key,
            label: label.trim(),
            valueType,
            source,
            sourceRef: sourceRef.trim(),
            position: columns.length,
        })
    }

    return (
        <>
            <Button
                variant='outline'
                size='sm'
                className='h-7 gap-1.5 text-xs'
                onClick={() => setOpen(true)}
            >
                <Settings2 className='size-3.5' />
                Columns
                {columns.length > 0 && (
                    <span className='text-white/50'>({columns.length})</span>
                )}
            </Button>

            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className='max-w-lg'>
                    <DialogTitle>Custom columns</DialogTitle>
                    <DialogDescription>
                        Show the dimensions you care about. Each column reads a field from
                        a trace's per-call metadata.
                    </DialogDescription>

                    <div className='flex flex-col gap-2 mt-2'>
                        {columns.length === 0 ? (
                            <p className='text-xs text-white/40 py-2'>
                                No custom columns yet. Add one below.
                            </p>
                        ) : (
                            columns.map((c) => (
                                <div
                                    key={c.key}
                                    className='flex items-center justify-between gap-2 rounded-md border border-brand-main-600 bg-brand-main-800/60 px-3 py-2'
                                >
                                    <div className='flex flex-col min-w-0'>
                                        <span className='text-xs text-white/90 truncate'>
                                            {c.label}
                                        </span>
                                        <span className='text-[11px] text-white/40 font-mono truncate'>
                                            {c.sourceRef} · {c.valueType}
                                        </span>
                                    </div>
                                    <Button
                                        variant='ghost'
                                        size='icon'
                                        className='size-7 shrink-0'
                                        disabled={remove.isPending}
                                        onClick={() => remove.mutate(c.key)}
                                    >
                                        <Trash2 className='size-3.5 text-white/50' />
                                    </Button>
                                </div>
                            ))
                        )}
                    </div>

                    <div className='mt-4 flex flex-col gap-3 border-t border-brand-main-600 pt-4'>
                        <div className='grid grid-cols-2 gap-3'>
                            <div className='flex flex-col gap-1'>
                                <Label className='text-xs'>Key</Label>
                                <Input
                                    value={key}
                                    onChange={(e) => setKey(e.target.value)}
                                    placeholder='customer_tier'
                                    className='h-8 text-xs'
                                />
                                {key !== '' && !keyValid && (
                                    <span className='text-[11px] text-red-400'>
                                        Letters, numbers, underscore only.
                                    </span>
                                )}
                            </div>
                            <div className='flex flex-col gap-1'>
                                <Label className='text-xs'>Label</Label>
                                <Input
                                    value={label}
                                    onChange={(e) => setLabel(e.target.value)}
                                    placeholder='Customer tier'
                                    className='h-8 text-xs'
                                />
                            </div>
                        </div>
                        <div className='grid grid-cols-2 gap-3'>
                            <div className='flex flex-col gap-1'>
                                <Label className='text-xs'>Source</Label>
                                <Select value={source} onValueChange={setSource}>
                                    <SelectTrigger className={SELECT_TRIGGER_CLASS}>
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent className={SELECT_CONTENT_CLASS}>
                                        {SOURCES.map((s) => (
                                            <SelectItem key={s.value} value={s.value} className='text-xs'>
                                                {s.label}
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            </div>
                            <div className='flex flex-col gap-1'>
                                <Label className='text-xs'>Type</Label>
                                <Select value={valueType} onValueChange={setValueType}>
                                    <SelectTrigger className={SELECT_TRIGGER_CLASS}>
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent className={SELECT_CONTENT_CLASS}>
                                        {VALUE_TYPES.map((t) => (
                                            <SelectItem key={t} value={t} className='text-xs capitalize'>
                                                {t}
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            </div>
                        </div>
                        <div className='flex flex-col gap-1'>
                            <Label className='text-xs'>{sourceMeta.refLabel}</Label>
                            <Input
                                value={sourceRef}
                                onChange={(e) => setSourceRef(e.target.value)}
                                placeholder={sourceMeta.refHint}
                                className='h-8 text-xs'
                            />
                        </div>
                        <Button
                            size='sm'
                            className='h-8 gap-1.5 self-start text-xs'
                            disabled={!canAdd || upsert.isPending}
                            onClick={onAdd}
                        >
                            <Plus className='size-3.5' />
                            Add column
                        </Button>
                    </div>
                </DialogContent>
            </Dialog>
        </>
    )
}
