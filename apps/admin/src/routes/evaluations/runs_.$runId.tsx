import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useEvalRun, useEvalRunItems, useEvalRunSummary, useCancelEvalRun } from '@/hooks/evaluations/use-evals'
import { ui } from '@everstack/ui'


export const Route = createFileRoute('/evaluations/runs_/$runId')({
    component: EvalRunDetailPage,
})

function statusBadge(status: string) {
    const statusMap: Record<string, { className: string; label: string }> = {
        pending: { className: 'bg-yellow-500/20 text-yellow-400', label: 'Pending' },
        running: { className: 'bg-blue-500/20 text-blue-400', label: 'Running' },
        completed: { className: 'bg-emerald-500/20 text-emerald-400', label: 'Completed' },
        failed: { className: 'bg-red-500/20 text-red-400', label: 'Failed' },
        cancelled: { className: 'bg-zinc-500/20 text-zinc-400', label: 'Cancelled' },
    }
    const s = statusMap[status?.toLowerCase()] ?? statusMap.pending
    return <Badge variant="secondary" className={s.className}>{s.label}</Badge>
}

function EvalRunDetailPage() {
    const { runId } = Route.useParams()
    const navigate = useNavigate()
    const { data: run, isLoading: runLoading } = useEvalRun(runId)
    const { data: items } = useEvalRunItems(runId)
    const { data: summary } = useEvalRunSummary(runId)
    const cancelMutation = useCancelEvalRun()

    const handleCancel = async () => {
        if (!confirm('Are you sure you want to cancel this evaluation run?')) return
        await cancelMutation.mutateAsync(runId)
    }

    if (runLoading) {
        return (
            <div className="p-6">
                <div className="text-zinc-400">Loading eval run...</div>
            </div>
        )
    }

    if (!run) {
        return (
            <div className="p-6">
                <div className="text-zinc-400">Eval run not found.</div>
            </div>
        )
    }

    const totalItems = (run as any).totalItems ?? 0
    const completedItems = (run as any).completedItems ?? 0
    const progressPercent = totalItems > 0 ? (completedItems / totalItems) * 100 : 0
    const isRunning = (run as any).status?.toLowerCase() === 'running'
    const isPending = (run as any).status?.toLowerCase() === 'pending'

    return (
        <div className="p-6 space-y-6">
            <div className="flex items-center gap-3">
                <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => navigate({ to: '/evaluations/runs' })}
                    className="text-zinc-400 hover:text-white"
                >
                    <Icon icon="lucide:arrow-left" className="h-4 w-4 mr-1" />
                    Back
                </Button>
            </div>

            <div className="flex items-center justify-between">
                <div>
                    <div className="flex items-center gap-3">
                        <h1 className="text-2xl font-bold text-white">{(run as any).name ?? 'Eval Run'}</h1>
                        {statusBadge((run as any).status)}
                    </div>
                    {(run as any).description && (
                        <p className="text-zinc-400 mt-1">{(run as any).description}</p>
                    )}
                </div>
                {(isRunning || isPending) && (
                    <Button
                        variant="outline"
                        className="border-red-500/50 text-red-400 hover:bg-red-500/10"
                        onClick={handleCancel}
                        disabled={cancelMutation.isPending}
                    >
                        <Icon icon="lucide:x" className="mr-2 h-4 w-4" />
                        {cancelMutation.isPending ? 'Cancelling...' : 'Cancel Run'}
                    </Button>
                )}
            </div>

            {/* Progress */}
            <Card className="border-zinc-800 bg-zinc-950">
                <CardHeader>
                    <CardTitle className="text-white text-lg">Progress</CardTitle>
                </CardHeader>
                <CardContent>
                    <div className="space-y-2">
                        <div className="flex justify-between text-sm">
                            <span className="text-zinc-400">{completedItems} of {totalItems} items completed</span>
                            <span className="text-zinc-400">{Math.round(progressPercent)}%</span>
                        </div>
                        <Progress value={progressPercent} className="h-2" />
                    </div>
                </CardContent>
            </Card>

            {/* Score Summary */}
            {summary && (
                <Card className="border-zinc-800 bg-zinc-950">
                    <CardHeader>
                        <CardTitle className="text-white text-lg">Score Summary</CardTitle>
                        <CardDescription className="text-zinc-400">
                            Aggregate scores across all evaluated items
                        </CardDescription>
                    </CardHeader>
                    <CardContent>
                        <div className="grid grid-cols-2 md:grid-cols-4 gap-4">
                            {(summary as any).scores?.map?.((score: any) => (
                                <div key={score.name} className="bg-zinc-900 rounded-lg p-4 border border-zinc-800">
                                    <div className="text-zinc-400 text-sm">{score.name}</div>
                                    <div className="text-2xl font-bold text-white mt-1">
                                        {typeof score.avgScore === 'number' ? score.avgScore.toFixed(2) : score.avgScore ?? '-'}
                                    </div>
                                    {score.minScore !== undefined && (
                                        <div className="text-xs text-zinc-500 mt-1">
                                            min: {score.minScore?.toFixed?.(2) ?? score.minScore} / max: {score.maxScore?.toFixed?.(2) ?? score.maxScore}
                                        </div>
                                    )}
                                </div>
                            )) ?? (
                                <div className="text-zinc-500 col-span-4">No scores available yet.</div>
                            )}
                        </div>
                    </CardContent>
                </Card>
            )}

            {/* Items Table */}
            <Card className="border-zinc-800 bg-zinc-950">
                <CardHeader>
                    <CardTitle className="text-white text-lg">Per-Item Results</CardTitle>
                    <CardDescription className="text-zinc-400">
                        {items?.length ?? 0} items evaluated
                    </CardDescription>
                </CardHeader>
                <CardContent>
                    {!items || items.length === 0 ? (
                        <div className="text-center py-8 text-zinc-500">
                            {isRunning || isPending ? 'Evaluation in progress...' : 'No items evaluated.'}
                        </div>
                    ) : (
                        <Table>
                            <TableHeader>
                                <TableRow className="border-zinc-800">
                                    <TableHead className="text-zinc-400 w-[50px]">#</TableHead>
                                    <TableHead className="text-zinc-400">Input</TableHead>
                                    <TableHead className="text-zinc-400">Output</TableHead>
                                    <TableHead className="text-zinc-400">Status</TableHead>
                                    <TableHead className="text-zinc-400">Scores</TableHead>
                                    <TableHead className="text-zinc-400">Latency</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {items.map((item: any, idx: number) => (
                                    <TableRow key={item.id ?? idx} className="border-zinc-800">
                                        <TableCell className="text-zinc-500">{idx + 1}</TableCell>
                                        <TableCell className="text-white font-mono text-xs max-w-[200px] truncate">
                                            {JSON.stringify(item.input)}
                                        </TableCell>
                                        <TableCell className="text-zinc-400 font-mono text-xs max-w-[200px] truncate">
                                            {item.output ? JSON.stringify(item.output) : '-'}
                                        </TableCell>
                                        <TableCell>{statusBadge(item.status)}</TableCell>
                                        <TableCell className="text-zinc-400 text-sm">
                                            {item.scores
                                                ? Object.entries(item.scores).map(([k, v]) => `${k}: ${v}`).join(', ')
                                                : '-'}
                                        </TableCell>
                                        <TableCell className="text-zinc-400 text-sm">
                                            {item.latencyMs ? `${item.latencyMs}ms` : '-'}
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    )}
                </CardContent>
            </Card>
        </div>
    )
}
