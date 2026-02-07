import { useState } from 'react'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import {
    Star,
    Plus,
    Trash2,
    CheckCircle2,
    XCircle,
    Hash,
    Tag,
    MessageSquare,
    Loader2,
} from 'lucide-react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { getTraceScores, createScore, deleteScore } from '@/server/traces'

const { Badge, Button } = ui

interface ScoresPanelProps {
    traceId: string
}

export function ScoresPanel({ traceId }: ScoresPanelProps) {
    const queryClient = useQueryClient()
    const [showAddForm, setShowAddForm] = useState(false)

    const { data: scores = [], isLoading } = useQuery({
        queryKey: ['trace-scores', traceId],
        queryFn: () => getTraceScores(traceId),
        enabled: !!traceId,
    })

    const createMutation = useMutation({
        mutationFn: (params: {
            traceId: string
            name: string
            source: string
            dataType: string
            numericValue?: number
            stringValue?: string
            booleanValue?: boolean
            comment?: string
        }) => createScore(params),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: ['trace-scores', traceId] })
            setShowAddForm(false)
        },
    })

    const deleteMutation = useMutation({
        mutationFn: (params: { scoreId: string; traceId: string }) =>
            deleteScore(params.scoreId, params.traceId),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: ['trace-scores', traceId] })
        },
    })

    // Group scores by name
    const groupedScores = scores.reduce<Record<string, typeof scores>>((acc, score) => {
        const name = score.name || 'Unnamed'
        if (!acc[name]) acc[name] = []
        acc[name].push(score)
        return acc
    }, {})

    if (isLoading) {
        return (
            <div className="flex items-center justify-center h-32">
                <Loader2 className="size-5 animate-spin text-zinc-400" />
            </div>
        )
    }

    return (
        <div className="space-y-3">
            <div className="flex items-center justify-between">
                <div className="flex items-center gap-2">
                    <Star className="h-4 w-4 text-brand-main-200" />
                    <span className="font-medium text-sm text-zinc-200">
                        Scores ({scores.length})
                    </span>
                </div>
                <Button
                    variant="ghost"
                    size="sm"
                    className="h-7 text-xs gap-1 text-zinc-400 hover:text-zinc-200"
                    onClick={() => setShowAddForm(!showAddForm)}
                >
                    <Plus className="h-3 w-3" />
                    Add Score
                </Button>
            </div>

            {showAddForm && (
                <AddScoreForm
                    traceId={traceId}
                    onSubmit={(params) => createMutation.mutate(params)}
                    onCancel={() => setShowAddForm(false)}
                    isSubmitting={createMutation.isPending}
                />
            )}

            {scores.length === 0 && !showAddForm ? (
                <div className="flex flex-col items-center justify-center h-24 text-zinc-500 gap-2">
                    <Star className="size-6 opacity-20" />
                    <span className="text-xs">No scores yet</span>
                </div>
            ) : (
                <div className="space-y-2">
                    {Object.entries(groupedScores).map(([name, nameScores]) => (
                        <div
                            key={name}
                            className="bg-brand-main-600/10 rounded-md p-3 border border-brand-main-500"
                        >
                            <div className="flex items-center justify-between mb-2">
                                <span className="text-sm font-medium text-zinc-200">
                                    {name}
                                </span>
                                <Badge
                                    variant="outline"
                                    className="text-[10px] text-zinc-400 border-zinc-500/30"
                                >
                                    {nameScores.length}
                                </Badge>
                            </div>
                            <div className="space-y-1.5">
                                {nameScores.map((score) => (
                                    <ScoreCard
                                        key={score.id}
                                        score={score}
                                        onDelete={() =>
                                            deleteMutation.mutate({
                                                scoreId: score.id,
                                                traceId,
                                            })
                                        }
                                    />
                                ))}
                            </div>
                        </div>
                    ))}
                </div>
            )}
        </div>
    )
}

function ScoreCard({
    score,
    onDelete,
}: {
    score: {
        id: string
        dataType: string
        source: string
        numericValue?: number
        stringValue?: string
        booleanValue?: boolean
        comment?: string
    }
    onDelete: () => void
}) {
    const sourceColor: Record<string, string> = {
        ANNOTATION: 'text-sky-400 border-sky-500/30 bg-sky-500/10',
        API: 'text-violet-400 border-violet-500/30 bg-violet-500/10',
        EVAL: 'text-amber-400 border-amber-500/30 bg-amber-500/10',
    }

    const typeColor: Record<string, string> = {
        NUMERIC: 'text-emerald-400 border-emerald-500/30 bg-emerald-500/10',
        CATEGORICAL: 'text-violet-400 border-violet-500/30 bg-violet-500/10',
        BOOLEAN: 'text-sky-400 border-sky-500/30 bg-sky-500/10',
    }

    return (
        <div className="flex items-center justify-between gap-2 py-1.5 px-2 rounded bg-brand-main-700/30">
            <div className="flex items-center gap-2 flex-1 min-w-0">
                {/* Value display */}
                {score.dataType === 'NUMERIC' && score.numericValue !== undefined && (
                    <div className="flex items-center gap-1.5">
                        <Hash className="h-3 w-3 text-emerald-400" />
                        <span className="text-sm font-mono text-emerald-300">
                            {score.numericValue.toFixed(
                                score.numericValue % 1 === 0 ? 0 : 2
                            )}
                        </span>
                        {/* Color bar for 0-1 range */}
                        {score.numericValue >= 0 && score.numericValue <= 1 && (
                            <div className="w-16 h-1.5 bg-brand-main-700 rounded-full overflow-hidden">
                                <div
                                    className={cn(
                                        'h-full rounded-full',
                                        score.numericValue >= 0.7
                                            ? 'bg-emerald-500'
                                            : score.numericValue >= 0.4
                                              ? 'bg-amber-500'
                                              : 'bg-rose-500'
                                    )}
                                    style={{
                                        width: `${score.numericValue * 100}%`,
                                    }}
                                />
                            </div>
                        )}
                    </div>
                )}
                {score.dataType === 'BOOLEAN' && score.booleanValue !== undefined && (
                    <div className="flex items-center gap-1">
                        {score.booleanValue ? (
                            <CheckCircle2 className="h-4 w-4 text-emerald-400" />
                        ) : (
                            <XCircle className="h-4 w-4 text-rose-400" />
                        )}
                    </div>
                )}
                {score.dataType === 'CATEGORICAL' && score.stringValue && (
                    <div className="flex items-center gap-1">
                        <Tag className="h-3 w-3 text-violet-400" />
                        <span className="text-xs font-mono text-violet-300">
                            {score.stringValue}
                        </span>
                    </div>
                )}

                {/* Badges */}
                <Badge
                    variant="outline"
                    className={cn(
                        'text-[9px] px-1 py-0',
                        typeColor[score.dataType] || ''
                    )}
                >
                    {score.dataType}
                </Badge>
                <Badge
                    variant="outline"
                    className={cn(
                        'text-[9px] px-1 py-0',
                        sourceColor[score.source] || ''
                    )}
                >
                    {score.source}
                </Badge>

                {score.comment && (
                    <span
                        className="text-[10px] text-zinc-500 truncate"
                        title={score.comment}
                    >
                        <MessageSquare className="h-2.5 w-2.5 inline mr-0.5" />
                        {score.comment}
                    </span>
                )}
            </div>

            <Button
                variant="ghost"
                size="icon"
                className="h-5 w-5 text-zinc-500 hover:text-rose-400"
                onClick={onDelete}
            >
                <Trash2 className="h-3 w-3" />
            </Button>
        </div>
    )
}

function AddScoreForm({
    traceId,
    onSubmit,
    onCancel,
    isSubmitting,
}: {
    traceId: string
    onSubmit: (params: {
        traceId: string
        name: string
        source: string
        dataType: string
        numericValue?: number
        stringValue?: string
        booleanValue?: boolean
        comment?: string
    }) => void
    onCancel: () => void
    isSubmitting: boolean
}) {
    const [name, setName] = useState('')
    const [dataType, setDataType] = useState<'NUMERIC' | 'CATEGORICAL' | 'BOOLEAN'>('NUMERIC')
    const [numericValue, setNumericValue] = useState('')
    const [stringValue, setStringValue] = useState('')
    const [booleanValue, setBooleanValue] = useState(true)
    const [comment, setComment] = useState('')

    const handleSubmit = (e: React.FormEvent) => {
        e.preventDefault()
        if (!name.trim()) return

        const params: Parameters<typeof onSubmit>[0] = {
            traceId,
            name: name.trim(),
            source: 'ANNOTATION',
            dataType,
        }

        if (dataType === 'NUMERIC') {
            params.numericValue = parseFloat(numericValue) || 0
        } else if (dataType === 'CATEGORICAL') {
            params.stringValue = stringValue
        } else if (dataType === 'BOOLEAN') {
            params.booleanValue = booleanValue
        }

        if (comment.trim()) {
            params.comment = comment.trim()
        }

        onSubmit(params)
    }

    return (
        <form
            onSubmit={handleSubmit}
            className="bg-brand-main-600/10 rounded-md p-3 border border-brand-main-500 space-y-3"
        >
            <div className="grid grid-cols-2 gap-2">
                <div>
                    <label className="text-[10px] text-zinc-400 mb-1 block">Name</label>
                    <input
                        type="text"
                        value={name}
                        onChange={(e) => setName(e.target.value)}
                        placeholder="e.g., quality, accuracy"
                        className="w-full bg-brand-main-700 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none"
                    />
                </div>
                <div>
                    <label className="text-[10px] text-zinc-400 mb-1 block">Type</label>
                    <select
                        value={dataType}
                        onChange={(e) => setDataType(e.target.value as typeof dataType)}
                        className="w-full bg-brand-main-700 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none"
                    >
                        <option value="NUMERIC">Numeric</option>
                        <option value="CATEGORICAL">Categorical</option>
                        <option value="BOOLEAN">Boolean</option>
                    </select>
                </div>
            </div>

            <div>
                <label className="text-[10px] text-zinc-400 mb-1 block">Value</label>
                {dataType === 'NUMERIC' && (
                    <input
                        type="number"
                        step="any"
                        value={numericValue}
                        onChange={(e) => setNumericValue(e.target.value)}
                        placeholder="0.0"
                        className="w-full bg-brand-main-700 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none"
                    />
                )}
                {dataType === 'CATEGORICAL' && (
                    <input
                        type="text"
                        value={stringValue}
                        onChange={(e) => setStringValue(e.target.value)}
                        placeholder="Category label"
                        className="w-full bg-brand-main-700 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none"
                    />
                )}
                {dataType === 'BOOLEAN' && (
                    <div className="flex gap-2">
                        <button
                            type="button"
                            onClick={() => setBooleanValue(true)}
                            className={cn(
                                'flex-1 py-1.5 rounded text-xs border',
                                booleanValue
                                    ? 'bg-emerald-500/20 border-emerald-500/30 text-emerald-300'
                                    : 'bg-brand-main-700 border-brand-main-500 text-zinc-400'
                            )}
                        >
                            True
                        </button>
                        <button
                            type="button"
                            onClick={() => setBooleanValue(false)}
                            className={cn(
                                'flex-1 py-1.5 rounded text-xs border',
                                !booleanValue
                                    ? 'bg-rose-500/20 border-rose-500/30 text-rose-300'
                                    : 'bg-brand-main-700 border-brand-main-500 text-zinc-400'
                            )}
                        >
                            False
                        </button>
                    </div>
                )}
            </div>

            <div>
                <label className="text-[10px] text-zinc-400 mb-1 block">Comment (optional)</label>
                <input
                    type="text"
                    value={comment}
                    onChange={(e) => setComment(e.target.value)}
                    placeholder="Add a note..."
                    className="w-full bg-brand-main-700 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none"
                />
            </div>

            <div className="flex justify-end gap-2">
                <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    className="h-7 text-xs"
                    onClick={onCancel}
                >
                    Cancel
                </Button>
                <Button
                    type="submit"
                    size="sm"
                    className="h-7 text-xs"
                    disabled={!name.trim() || isSubmitting}
                >
                    {isSubmitting ? (
                        <Loader2 className="h-3 w-3 animate-spin" />
                    ) : (
                        'Save'
                    )}
                </Button>
            </div>
        </form>
    )
}
