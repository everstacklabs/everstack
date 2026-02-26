import { useState, useCallback } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useAnnotationQueue, useQueueStats, useSubmitAnnotation } from '@/hooks/evaluations/use-annotations'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { getNextItem, skipItem } from '@/server/annotations'
import { useSession } from '@/hooks/auth'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { Icon } from '@iconify/react'

const {
    Button,
    Card,
    CardHeader,
    CardTitle,
    CardContent,
    Input,
    Label,
    Badge,
    Textarea,
} = ui

export const Route = createFileRoute('/evaluations/annotation-queues_/$queueId_/annotate')({
    component: AnnotateWorkspacePage,
})

function AnnotateWorkspacePage() {
    const { queueId } = Route.useParams()
    const navigate = useNavigate()
    const { data: session } = useSession()
    const orgId = session?.user?.organizations?.[0]?.id ?? ''
    const { data: queue } = useAnnotationQueue(queueId)
    const { data: stats } = useQueueStats(queueId)
    const { data: scoreConfigs } = useScoreConfigs()
    const submitMutation = useSubmitAnnotation()
    const queryClient = useQueryClient()

    const [scores, setScores] = useState<Record<string, number>>({})
    const [comment, setComment] = useState('')
    const [isSkipping, setIsSkipping] = useState(false)

    // Fetch next item
    const { data: nextItemData, isLoading: loadingNext, refetch: refetchNext } = useQuery({
        queryKey: ['annotation-next-item', orgId, queueId],
        queryFn: async () => {
            const response = await getNextItem({ tenantId: orgId, queueId })
            return response
        },
        enabled: !!orgId && !!queueId,
        refetchOnWindowFocus: false,
        staleTime: 0,
    })

    const currentItem = (nextItemData as any)?.item

    const handleScoreChange = useCallback((configId: string, value: number) => {
        setScores(prev => ({ ...prev, [configId]: value }))
    }, [])

    const handleSubmit = async () => {
        if (!currentItem) return
        try {
            await submitMutation.mutateAsync({
                queueId,
                itemId: currentItem.id,
                scores,
                comment: comment || undefined,
            })
            setScores({})
            setComment('')
            await refetchNext()
            queryClient.invalidateQueries({ queryKey: ['annotation-queue-stats'] })
        } catch {
            // Error handled by mutation
        }
    }

    const handleSkip = async () => {
        if (!currentItem) return
        setIsSkipping(true)
        try {
            await skipItem({ tenantId: orgId, queueId, itemId: currentItem.id })
            setScores({})
            setComment('')
            await refetchNext()
            queryClient.invalidateQueries({ queryKey: ['annotation-queue-stats'] })
        } finally {
            setIsSkipping(false)
        }
    }

    // Get the score configs relevant to this queue
    const queueScoreConfigIds = (queue as any)?.scoreConfigIds ?? []
    const relevantConfigs = scoreConfigs?.filter((sc: any) => queueScoreConfigIds.includes(sc.id)) ?? []

    return (
        <div className="flex flex-col h-full">
            {/* Top bar */}
            <div className="border-b border-zinc-800 px-4 py-3 flex items-center justify-between bg-zinc-950">
                <div className="flex items-center gap-3">
                    <Button
                        variant="ghost"
                        size="sm"
                        onClick={() => navigate({ to: '/evaluations/annotation-queues/$queueId', params: { queueId } })}
                        className="text-zinc-400 hover:text-white"
                    >
                        <Icon icon="lucide:arrow-left" className="h-4 w-4 mr-1" />
                        Back to Queue
                    </Button>
                    <span className="text-white font-semibold">{(queue as any)?.name ?? 'Annotate'}</span>
                </div>
                {stats && (
                    <div className="flex items-center gap-3">
                        <Badge variant="secondary" className="bg-yellow-500/20 text-yellow-400">
                            {(stats as any).pendingItems ?? 0} remaining
                        </Badge>
                        <Badge variant="secondary" className="bg-emerald-500/20 text-emerald-400">
                            {(stats as any).completedItems ?? 0} completed
                        </Badge>
                    </div>
                )}
            </div>

            {/* Main workspace */}
            <div className="flex-1 flex overflow-hidden">
                {/* Left panel: Trace viewer */}
                <div className="flex-1 border-r border-zinc-800 overflow-auto p-6">
                    {loadingNext ? (
                        <div className="flex items-center justify-center h-full text-zinc-400">
                            Loading next item...
                        </div>
                    ) : !currentItem ? (
                        <div className="flex flex-col items-center justify-center h-full text-zinc-500 gap-4">
                            <Icon icon="lucide:check-circle" className="h-12 w-12 text-emerald-500" />
                            <p className="text-lg">All items have been annotated!</p>
                            <Button
                                variant="outline"
                                className="border-zinc-700 text-zinc-300"
                                onClick={() => navigate({ to: '/evaluations/annotation-queues/$queueId', params: { queueId } })}
                            >
                                Back to Queue
                            </Button>
                        </div>
                    ) : (
                        <div className="space-y-4">
                            <div className="flex items-center gap-2 text-sm text-zinc-500">
                                <span>Trace ID:</span>
                                <span className="font-mono text-zinc-300">{currentItem.traceId}</span>
                            </div>
                            {currentItem.observationId && (
                                <div className="flex items-center gap-2 text-sm text-zinc-500">
                                    <span>Observation ID:</span>
                                    <span className="font-mono text-zinc-300">{currentItem.observationId}</span>
                                </div>
                            )}

                            <Card className="border-zinc-800 bg-zinc-900">
                                <CardHeader>
                                    <CardTitle className="text-white text-sm">Trace Content</CardTitle>
                                </CardHeader>
                                <CardContent>
                                    <div className="bg-zinc-950 rounded p-4 border border-zinc-800 min-h-[300px]">
                                        <p className="text-zinc-500 text-sm italic">
                                            Trace viewer will be integrated here. The trace data for {currentItem.traceId} would be displayed,
                                            showing the full request/response, model used, and any observations.
                                        </p>
                                        {currentItem.metadata && (
                                            <pre className="mt-4 text-xs text-zinc-400 font-mono overflow-auto">
                                                {JSON.stringify(currentItem.metadata, null, 2)}
                                            </pre>
                                        )}
                                    </div>
                                </CardContent>
                            </Card>
                        </div>
                    )}
                </div>

                {/* Right panel: Score form */}
                <div className="w-[400px] overflow-auto p-6 bg-zinc-950/50">
                    {currentItem && (
                        <div className="space-y-6">
                            <h3 className="text-white font-semibold">Scores</h3>

                            {relevantConfigs.length === 0 ? (
                                <p className="text-zinc-500 text-sm">No score configs assigned to this queue.</p>
                            ) : (
                                relevantConfigs.map((config: any) => (
                                    <div key={config.id} className="space-y-2">
                                        <Label className="text-zinc-200">{config.name}</Label>
                                        {config.description && (
                                            <p className="text-zinc-500 text-xs">{config.description}</p>
                                        )}

                                        {config.dataType === 'boolean' ? (
                                            <div className="flex gap-2">
                                                <Button
                                                    type="button"
                                                    size="sm"
                                                    variant={scores[config.id] === 1 ? 'default' : 'outline'}
                                                    className={scores[config.id] === 1 ? 'bg-emerald-600' : 'border-zinc-700 text-zinc-300'}
                                                    onClick={() => handleScoreChange(config.id, 1)}
                                                >
                                                    Yes
                                                </Button>
                                                <Button
                                                    type="button"
                                                    size="sm"
                                                    variant={scores[config.id] === 0 ? 'default' : 'outline'}
                                                    className={scores[config.id] === 0 ? 'bg-red-600' : 'border-zinc-700 text-zinc-300'}
                                                    onClick={() => handleScoreChange(config.id, 0)}
                                                >
                                                    No
                                                </Button>
                                            </div>
                                        ) : (
                                            <Input
                                                type="number"
                                                min={config.minValue ?? 0}
                                                max={config.maxValue ?? 1}
                                                step={0.1}
                                                value={scores[config.id] ?? ''}
                                                onChange={(e) => handleScoreChange(config.id, Number(e.target.value))}
                                                placeholder={`${config.minValue ?? 0} - ${config.maxValue ?? 1}`}
                                                className="border-zinc-700 bg-zinc-900 text-white w-full"
                                            />
                                        )}
                                    </div>
                                ))
                            )}

                            <div className="space-y-2">
                                <Label className="text-zinc-200">Comment (optional)</Label>
                                <Textarea
                                    value={comment}
                                    onChange={(e: React.ChangeEvent<HTMLTextAreaElement>) => setComment(e.target.value)}
                                    rows={3}
                                    placeholder="Any additional notes..."
                                    className="border-zinc-700 bg-zinc-900 text-white"
                                />
                            </div>

                            <div className="flex gap-2 pt-4">
                                <Button
                                    variant="outline"
                                    className="flex-1 border-zinc-700 text-zinc-300"
                                    onClick={handleSkip}
                                    disabled={isSkipping}
                                >
                                    {isSkipping ? 'Skipping...' : 'Skip'}
                                </Button>
                                <Button
                                    className="flex-1 bg-emerald-600 hover:bg-emerald-500"
                                    onClick={handleSubmit}
                                    disabled={submitMutation.isPending}
                                >
                                    {submitMutation.isPending ? 'Submitting...' : 'Submit'}
                                </Button>
                            </div>

                            {submitMutation.error && (
                                <div className="rounded-lg border border-red-500/20 bg-red-500/10 p-3 text-sm text-red-400">
                                    {(submitMutation.error as Error).message}
                                </div>
                            )}
                        </div>
                    )}
                </div>
            </div>
        </div>
    )
}
