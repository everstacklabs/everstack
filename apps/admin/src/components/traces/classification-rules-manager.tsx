import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { Tags, Trash2, Plus } from 'lucide-react'
import {
    listClassificationRules,
    addClassificationRule,
    deleteClassificationRule,
} from '@/server/traces'
import type { ClassificationRule } from '@everstack/proto/everstack/traces/v1/traces_service_pb'

const { Dialog, DialogContent, DialogTitle, DialogDescription, Button, Input, Label, Badge } = ui

export const CLASSIFICATION_RULES_QUERY_KEY = ['trace-classification-rules'] as const

const EMPTY_RULES: ClassificationRule[] = []

const PATTERN_PATTERN = /^[a-zA-Z0-9_.:/%-]{1,128}$/
const KIND_PATTERN = /^[a-zA-Z0-9_ -]{1,40}$/

// ClassificationRulesManager lets a tenant extend the built-in trace-kind
// classifier with their own SpanName patterns, e.g. "retriever.% -> retrieval",
// so the Type column shows kinds that matter to them.
export function ClassificationRulesManager() {
    const queryClient = useQueryClient()
    const [open, setOpen] = useState(false)
    const [pattern, setPattern] = useState('')
    const [kind, setKind] = useState('')

    const { data: rules = EMPTY_RULES } = useQuery({
        queryKey: CLASSIFICATION_RULES_QUERY_KEY,
        queryFn: () => listClassificationRules(),
        staleTime: 60_000,
    })

    const invalidate = () =>
        queryClient.invalidateQueries({ queryKey: CLASSIFICATION_RULES_QUERY_KEY })

    const add = useMutation({
        mutationFn: () => addClassificationRule(pattern.trim(), kind.trim()),
        onSuccess: () => {
            invalidate()
            setPattern('')
            setKind('')
        },
        onError: (e: unknown) =>
            toast.error(e instanceof Error ? e.message : 'Failed to add rule'),
    })

    const remove = useMutation({
        mutationFn: (r: { pattern: string; kind: string }) =>
            deleteClassificationRule(r.pattern, r.kind),
        onSuccess: invalidate,
        onError: (e: unknown) =>
            toast.error(e instanceof Error ? e.message : 'Failed to remove rule'),
    })

    const patternValid = PATTERN_PATTERN.test(pattern)
    const kindValid = KIND_PATTERN.test(kind)
    const canAdd = patternValid && kindValid

    return (
        <>
            <Button
                variant="outline"
                size="sm"
                className="h-7 gap-1.5 text-xs"
                onClick={() => setOpen(true)}
            >
                <Tags className="size-3.5" />
                Rules
                {rules.length > 0 && <span className="text-white/50">({rules.length})</span>}
            </Button>

            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="max-w-lg">
                    <DialogTitle>Classification rules</DialogTitle>
                    <DialogDescription>
                        Tag traces by span name. Spans matching a pattern add the kind to the
                        trace's Type, on top of the built-in agent/workflow/sandbox kinds.
                    </DialogDescription>

                    <div className="flex flex-col gap-2 mt-2 max-h-72 overflow-auto">
                        {rules.length === 0 ? (
                            <p className="text-xs text-white/40 py-2">No rules yet. Add one below.</p>
                        ) : (
                            rules.map((r) => (
                                <div
                                    key={`${r.pattern}|${r.kind}`}
                                    className="flex items-center justify-between gap-2 rounded-md border border-brand-main-600 bg-brand-main-800/60 px-3 py-1.5"
                                >
                                    <div className="flex items-center gap-2 min-w-0">
                                        <span className="text-xs text-white/70 font-mono truncate">{r.pattern}</span>
                                        <span className="text-white/30">→</span>
                                        <Badge
                                            variant="outline"
                                            className="text-xs py-0.5 bg-brand-main-700/50 border-brand-main-500 text-white/80 capitalize"
                                        >
                                            {r.kind}
                                        </Badge>
                                    </div>
                                    <Button
                                        variant="ghost"
                                        size="icon"
                                        className="size-7 shrink-0"
                                        disabled={remove.isPending}
                                        onClick={() => remove.mutate({ pattern: r.pattern, kind: r.kind })}
                                    >
                                        <Trash2 className="size-3.5 text-white/50" />
                                    </Button>
                                </div>
                            ))
                        )}
                    </div>

                    <div className="mt-4 flex flex-col gap-3 border-t border-brand-main-600 pt-4">
                        <div className="grid grid-cols-2 gap-3">
                            <div className="flex flex-col gap-1">
                                <Label className="text-xs">Span name pattern</Label>
                                <Input
                                    value={pattern}
                                    onChange={(e) => setPattern(e.target.value)}
                                    placeholder="retriever.%"
                                    className="h-8 text-xs"
                                />
                                {pattern !== '' && !patternValid && (
                                    <span className="text-[11px] text-red-400">
                                        Use % as the wildcard; letters, numbers, . _ : / - only.
                                    </span>
                                )}
                            </div>
                            <div className="flex flex-col gap-1">
                                <Label className="text-xs">Kind</Label>
                                <Input
                                    value={kind}
                                    onChange={(e) => setKind(e.target.value)}
                                    placeholder="retrieval"
                                    className="h-8 text-xs"
                                />
                                {kind !== '' && !kindValid && (
                                    <span className="text-[11px] text-red-400">
                                        Letters, numbers, space, _ and - only.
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
                            Add rule
                        </Button>
                    </div>
                </DialogContent>
            </Dialog>
        </>
    )
}
