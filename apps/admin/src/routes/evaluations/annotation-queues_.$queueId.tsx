import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useAnnotationQueue, useQueueItems, useQueueStats } from '@/hooks/evaluations/use-annotations'
import { ui } from '@everstack/ui'


export const Route = createFileRoute('/evaluations/annotation-queues_/$queueId')({
    component: AnnotationQueueDetailPage,
})

function AnnotationQueueDetailPage() {
    const { queueId } = Route.useParams()
    const navigate = useNavigate()
    const { data: queue, isLoading: queueLoading } = useAnnotationQueue(queueId)
    const { data: items } = useQueueItems(queueId)
    const { data: stats } = useQueueStats(queueId)

    if (queueLoading) {
        return (
            <div className="p-6">
                <div className="text-zinc-400">Loading annotation queue...</div>
            </div>
        )
    }

    if (!queue) {
        return (
            <div className="p-6">
                <div className="text-zinc-400">Queue not found.</div>
            </div>
        )
    }

    const itemStatusBadge = (status: string) => {
        const map: Record<string, { className: string; label: string }> = {
            pending: { className: 'bg-yellow-500/20 text-yellow-400', label: 'Pending' },
            in_progress: { className: 'bg-blue-500/20 text-blue-400', label: 'In Progress' },
            completed: { className: 'bg-emerald-500/20 text-emerald-400', label: 'Completed' },
            skipped: { className: 'bg-zinc-500/20 text-zinc-400', label: 'Skipped' },
        }
        const s = map[status?.toLowerCase()] ?? map.pending
        return <Badge variant="secondary" className={s.className}>{s.label}</Badge>
    }

    return (
        <div className="p-6 space-y-6">
            <div className="flex items-center gap-3">
                <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => navigate({ to: '/evaluations/annotation-queues' })}
                    className="text-zinc-400 hover:text-white"
                >
                    <Icon icon="lucide:arrow-left" className="h-4 w-4 mr-1" />
                    Back
                </Button>
            </div>

            <div className="flex items-center justify-between">
                <div>
                    <h1 className="text-2xl font-bold text-white">{(queue as any).name ?? 'Annotation Queue'}</h1>
                    {(queue as any).description && (
                        <p className="text-zinc-400 mt-1">{(queue as any).description}</p>
                    )}
                </div>
                <Button
                    className="bg-emerald-600 hover:bg-emerald-500"
                    onClick={() => navigate({ to: '/evaluations/annotation-queues/$queueId/annotate', params: { queueId } })}
                >
                    <Icon icon="lucide:pen-tool" className="mr-2 h-4 w-4" />
                    Start Annotating
                </Button>
            </div>

            {/* Stats */}
            {stats && (
                <div className="grid grid-cols-2 md:grid-cols-4 gap-4">
                    <Card className="border-zinc-800 bg-zinc-950">
                        <CardContent className="pt-6">
                            <div className="text-zinc-400 text-sm">Total Items</div>
                            <div className="text-2xl font-bold text-white mt-1">{(stats as any).totalItems ?? 0}</div>
                        </CardContent>
                    </Card>
                    <Card className="border-zinc-800 bg-zinc-950">
                        <CardContent className="pt-6">
                            <div className="text-zinc-400 text-sm">Pending</div>
                            <div className="text-2xl font-bold text-yellow-400 mt-1">{(stats as any).pendingItems ?? 0}</div>
                        </CardContent>
                    </Card>
                    <Card className="border-zinc-800 bg-zinc-950">
                        <CardContent className="pt-6">
                            <div className="text-zinc-400 text-sm">Completed</div>
                            <div className="text-2xl font-bold text-emerald-400 mt-1">{(stats as any).completedItems ?? 0}</div>
                        </CardContent>
                    </Card>
                    <Card className="border-zinc-800 bg-zinc-950">
                        <CardContent className="pt-6">
                            <div className="text-zinc-400 text-sm">Skipped</div>
                            <div className="text-2xl font-bold text-zinc-400 mt-1">{(stats as any).skippedItems ?? 0}</div>
                        </CardContent>
                    </Card>
                </div>
            )}

            {/* Items Table */}
            <Card className="border-zinc-800 bg-zinc-950">
                <CardHeader>
                    <CardTitle className="text-white text-lg">Queue Items</CardTitle>
                    <CardDescription className="text-zinc-400">
                        {items?.length ?? 0} items in this queue
                    </CardDescription>
                </CardHeader>
                <CardContent>
                    {!items || items.length === 0 ? (
                        <div className="text-center py-8 text-zinc-500">
                            No items in this queue. Add items from traces to get started.
                        </div>
                    ) : (
                        <Table>
                            <TableHeader>
                                <TableRow className="border-zinc-800">
                                    <TableHead className="text-zinc-400 w-[50px]">#</TableHead>
                                    <TableHead className="text-zinc-400">Trace ID</TableHead>
                                    <TableHead className="text-zinc-400">Status</TableHead>
                                    <TableHead className="text-zinc-400">Annotator</TableHead>
                                    <TableHead className="text-zinc-400">Scores</TableHead>
                                    <TableHead className="text-zinc-400">Annotated At</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {items.map((item: any, idx: number) => (
                                    <TableRow key={item.id ?? idx} className="border-zinc-800">
                                        <TableCell className="text-zinc-500">{idx + 1}</TableCell>
                                        <TableCell className="text-white font-mono text-sm">
                                            {item.traceId?.substring(0, 12) ?? '-'}...
                                        </TableCell>
                                        <TableCell>{itemStatusBadge(item.status)}</TableCell>
                                        <TableCell className="text-zinc-400">{item.annotatorId || '-'}</TableCell>
                                        <TableCell className="text-zinc-400 text-sm">
                                            {item.scores
                                                ? Object.entries(item.scores).map(([k, v]) => `${k}: ${v}`).join(', ')
                                                : '-'}
                                        </TableCell>
                                        <TableCell className="text-zinc-400">
                                            {item.annotatedAt ? new Date(item.annotatedAt).toLocaleString() : '-'}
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
