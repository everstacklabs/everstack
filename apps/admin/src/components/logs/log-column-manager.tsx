import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { ArrowRight, Columns3, Plus, Trash2, X } from 'lucide-react'
import { QUIET_ICON_BUTTON } from '@/components/traces/saved-views'
import {
    listLogColumns,
    upsertLogColumn,
    deleteLogColumn,
    type LogColumnInput,
} from '@/server/logs'
import type { LogCustomColumnDef } from '@everstack/proto/everstack/logs/v1/logs_service_pb'

const {
    Dialog,
    DialogContent,
    DialogTitle,
    DialogDescription,
    Button,
    Input,
    Tooltip,
    TooltipProvider,
} = ui

export const LOG_COLUMNS_QUERY_KEY = ['log-custom-columns'] as const

const EMPTY_COLUMNS: LogCustomColumnDef[] = []

/** A stable key from the label ("Region" -> "region"), unique among the
 * existing columns since saving an existing key replaces that column. Keys
 * are letters, digits and underscores, at most 64. */
export function columnKey(source: string, existing: readonly { key: string }[]): string {
    const base = source
        .trim()
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, '_')
        .replace(/^_+|_+$/g, '')
        .slice(0, 60)
    if (!base) return ''
    const taken = new Set(existing.map((c) => c.key))
    let key = base
    for (let n = 2; taken.has(key); n++) key = `${base}_${n}`
    return key
}

// LogColumnManager lets a tenant define which LogAttributes fields surface as
// columns on the logs view, so the log structure is the user's, not only ours.
// Logs carry a flat string attribute bag, so a column is just a label over an
// attribute key (no value type / alternate source like traces).
export function LogColumnManager() {
    const queryClient = useQueryClient()
    const { data: columns = EMPTY_COLUMNS, isSuccess: loaded } = useQuery({
        queryKey: LOG_COLUMNS_QUERY_KEY,
        queryFn: () => listLogColumns(),
        staleTime: 60_000,
    })
    const [open, setOpen] = useState(false)
    const [label, setLabel] = useState('')
    const [attrKey, setAttrKey] = useState('')

    const invalidate = () =>
        queryClient.invalidateQueries({ queryKey: LOG_COLUMNS_QUERY_KEY })

    const upsert = useMutation({
        mutationFn: (input: LogColumnInput) => upsertLogColumn(input),
        onSuccess: () => {
            invalidate()
            setLabel('')
            setAttrKey('')
        },
        onError: (e: unknown) =>
            toast.error(e instanceof Error ? e.message : 'Failed to add column'),
    })

    const remove = useMutation({
        mutationFn: (k: string) => deleteLogColumn(k),
        onSuccess: invalidate,
        onError: (e: unknown) =>
            toast.error(e instanceof Error ? e.message : 'Failed to remove column'),
    })

    // Labels in other scripts slug to nothing; fall back to the attribute.
    const key = columnKey(label, columns) || columnKey(attrKey, columns) || columnKey(`column_${columns.length + 1}`, columns)
    // Until the list has loaded we cannot tell a new key from an existing one.
    const canAdd = loaded && label.trim() !== '' && attrKey.trim() !== ''

    const onAdd = () => {
        if (!canAdd) return
        upsert.mutate({
            key,
            label: label.trim(),
            attrKey: attrKey.trim(),
            position: columns.length,
        })
    }

    return (
        <>
            <TooltipProvider>
                <Tooltip content='Custom columns'>
                    <button
                        type='button'
                        aria-label='Custom columns'
                        className={`relative ${QUIET_ICON_BUTTON}`}
                        onClick={() => setOpen(true)}
                    >
                        <Columns3 className='size-3.5' />
                        {columns.length > 0 && (
                            <span className='absolute -top-0.5 -right-0.5 grid h-3.5 min-w-3.5 place-items-center rounded-full bg-[var(--es-press)] px-0.5 text-[9px] leading-none font-medium text-brand-main-200 shadow-[0_0_0_0.5px_var(--es-edge-strong)]'>
                                {columns.length}
                            </span>
                        )}
                    </button>
                </Tooltip>
            </TooltipProvider>

            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent showCloseButton={false} className='!gap-0 overflow-hidden !p-0 sm:max-w-[540px]'>
                    <div className='flex items-start gap-3 px-5 pt-[18px] pb-1'>
                        <div className='min-w-0'>
                            <DialogTitle className='text-[15px] font-semibold'>Custom columns</DialogTitle>
                            <DialogDescription className='mt-1 text-[13px] leading-normal text-brand-main-300'>
                                Show a log attribute on every line, after the built-in fields.
                            </DialogDescription>
                        </div>
                        <button
                            type='button'
                            aria-label='Close'
                            onClick={() => setOpen(false)}
                            className={`ml-auto ${QUIET_ICON_BUTTON}`}
                        >
                            <X className='size-4' />
                        </button>
                    </div>

                    {columns.length === 0 ? (
                        <div className='mx-5 mt-3.5 flex items-center gap-3.5 rounded-[10px] border border-dashed border-[var(--es-edge-strong)] p-4'>
                            <p className='flex-1 text-[13px] leading-normal text-brand-main-200'>
                                No custom columns yet. Add one to pull a value out of each log&apos;s attributes.
                            </p>
                            <span className='shrink-0 rounded-md bg-[var(--es-control-bg)] px-2 py-1 font-mono text-xs text-brand-main-200 shadow-[0_0_0_0.5px_var(--es-edge)]'>
                                … $0.0061 <span className='text-brand-main-400'>Region:</span> eu-west-1
                            </span>
                        </div>
                    ) : (
                        <ul className='mx-5 mt-3.5 max-h-64 overflow-auto rounded-[10px] shadow-[0_0_0_0.5px_var(--es-edge-strong)]'>
                            {columns.map((c) => (
                                <li
                                    key={c.key}
                                    className='group/col flex h-11 items-center gap-3 pr-2 pl-3 text-[13.5px] not-first:border-t not-first:border-[var(--es-edge)] hover:bg-[var(--es-hover)]'
                                >
                                    <span className='truncate text-brand-main-50'>{c.label}</span>
                                    <ArrowRight className='size-3 shrink-0 text-brand-main-450' aria-hidden />
                                    <span className='min-w-0 truncate font-mono text-xs text-brand-main-400'>{c.attrKey}</span>
                                    <button
                                        type='button'
                                        aria-label='Remove column'
                                        disabled={remove.isPending}
                                        onClick={() => remove.mutate(c.key)}
                                        className={`ml-auto ${QUIET_ICON_BUTTON} size-[26px] hover:text-danger`}
                                    >
                                        <Trash2 className='size-3.5' />
                                    </button>
                                </li>
                            ))}
                        </ul>
                    )}

                    <form
                        className='mx-5 mt-3 grid grid-cols-[1fr_1.25fr_auto] items-end gap-2'
                        onSubmit={(e) => {
                            e.preventDefault()
                            onAdd()
                        }}
                    >
                        <label className='flex flex-col gap-1.5 text-xs text-brand-main-400'>
                            Label
                            <Input
                                autoFocus
                                value={label}
                                onChange={(e) => setLabel(e.target.value)}
                                placeholder='Region'
                                className='h-8 text-[13.5px]'
                            />
                        </label>
                        <label className='flex flex-col gap-1.5 text-xs text-brand-main-400'>
                            Attribute
                            <Input
                                value={attrKey}
                                onChange={(e) => setAttrKey(e.target.value)}
                                placeholder='cloud.region'
                                spellCheck={false}
                                className='h-8 font-mono text-[12.5px]'
                            />
                        </label>
                        <Button type='submit' variant='outline' size='sm' className='h-8 gap-1.5' disabled={!canAdd || upsert.isPending}>
                            <Plus className='size-3.5' />
                            Add
                        </Button>
                    </form>
                    <p className='mx-5 mt-2 text-xs text-brand-main-450'>
                        Lines show it as{' '}
                        <code className='font-mono text-[11.5px] text-brand-main-300'>
                            {label.trim() || 'Region'}: {attrKey.trim() ? '<value>' : 'eu-west-1'}
                        </code>
                        . Lines without the attribute skip it.
                    </p>

                    <div className='mt-[18px] flex items-center gap-2 border-t border-[var(--es-edge)] px-5 py-3 text-[12.5px] text-brand-main-450'>
                        {columns.length === 0
                            ? 'Shown on every log line'
                            : `${columns.length} ${columns.length === 1 ? 'column' : 'columns'}`}
                        <span className='flex-1' />
                        <Button type='button' variant='outline' size='sm' onClick={() => setOpen(false)}>
                            Done
                        </Button>
                    </div>
                </DialogContent>
            </Dialog>
        </>
    )
}
