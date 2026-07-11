import { useState, useMemo } from 'react'
import { Link, useLocation, useNavigate } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { type ActionGroup } from '@/components/layout/topbar/types'
import { useAnnotationQueue, usePopulateFromTraces, usePopulateFromDataset } from '@/hooks/evaluations/use-annotations'
import { useDatasets } from '@/hooks/evaluations/use-datasets'
import { useMetricsDimensionOptions } from '@/hooks/observability/use-metrics'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'

const {
    Sheet,
    SheetContent,
    SheetHeader,
    SheetTitle,
    SheetDescription,
    SheetBody,
    Button,
    Input,
    Label,
    Select,
    SelectTrigger,
    SelectValue,
    SelectContent,
    SelectItem,
    Tabs,
    TabsList,
    TabsTrigger,
    TabsContent,
} = ui

function useQueueIdFromPath(): string {
    const { pathname } = useLocation()
    const segments = pathname.split('/').filter(Boolean)
    const queueIdIndex = segments.indexOf('annotation-queues')
    return queueIdIndex >= 0 && segments.length > queueIdIndex + 1 ? segments[queueIdIndex + 1] : ''
}

function QueueBreadcrumb() {
    const queueId = useQueueIdFromPath()
    const { data: queue, isLoading } = useAnnotationQueue(queueId)

    return (
        <div className="flex items-center gap-1.5">
            <Link to="/evaluations/annotation-queues" className="text-sm font-normal text-brand-main-300 hover:text-white/80 light:hover:text-black/80 transition-colors">
                Annotation Queues
            </Link>
            {queueId && (
                <>
                    <span className="text-brand-main-400 text-sm">/</span>
                    {isLoading ? (
                        <span className="inline-block h-4 w-24 rounded bg-white/10 light:bg-black/10 animate-pulse" />
                    ) : (
                        <span className="text-sm text-white light:text-brand-main-50 font-normal">
                            {(queue as any)?.name ?? queueId.substring(0, 12) + '...'}
                        </span>
                    )}
                </>
            )}
        </div>
    )
}

function StartAnnotatingButton() {
    const gate = useFeatureGate(FeatureKey.EVALUATIONS)
    const navigate = useNavigate()
    const { pathname } = useLocation()
    const queueId = useQueueIdFromPath()

    if (gate.isBlocked) return null
    if (pathname.includes('/annotate')) return null

    return (
        <Button
            variant="default"
            onClick={() => navigate({ to: '/evaluations/annotation-queues/$queueId/annotate', params: { queueId } })}
        >
            Start Annotating
        </Button>
    )
}

function PopulateButton() {
    const gate = useFeatureGate(FeatureKey.EVALUATIONS)
    const [open, setOpen] = useState(false)
    const [tab, setTab] = useState<string>('traces')

    // Traces form state
    const [model, setModel] = useState('')
    const [provider, setProvider] = useState('')
    const [statusCode, setStatusCode] = useState('')
    const [maxItems, setMaxItems] = useState(100)

    // Dataset form state
    const [datasetId, setDatasetId] = useState('')
    const [datasetMaxItems, setDatasetMaxItems] = useState(1000)

    const queueId = useQueueIdFromPath()
    const populateTraces = usePopulateFromTraces()
    const populateDataset = usePopulateFromDataset()
    const { data: datasets } = useDatasets()
    const { pathname } = useLocation()

    // Fetch unique models & providers from traces
    const { data: modelOptionsResp } = useMetricsDimensionOptions({}, 'model')
    const { data: providerOptionsResp } = useMetricsDimensionOptions({}, 'provider')

    const modelOptions = useMemo(() => {
        const options = modelOptionsResp?.series?.map((s) => s.metricName) ?? []
        return options.filter((opt) => opt && opt !== 'unknown').sort()
    }, [modelOptionsResp])

    const providerOptions = useMemo(() => {
        const options = providerOptionsResp?.series?.map((s) => s.metricName) ?? []
        return options.filter((opt) => opt && opt !== 'unknown').sort()
    }, [providerOptionsResp])

    if (gate.isBlocked) return null
    if (pathname.includes('/annotate')) return null

    const isPending = populateTraces.isPending || populateDataset.isPending

    const resetForm = () => {
        setModel('')
        setProvider('')
        setStatusCode('')
        setMaxItems(100)
        setDatasetId('')
        setDatasetMaxItems(1000)
    }

    const handleSubmitTraces = async () => {
        const filter: Record<string, unknown> = {}
        if (model && model !== 'all') filter.model = model
        if (provider && provider !== 'all') filter.provider = provider
        if (statusCode && statusCode !== 'all') filter.status_code = statusCode

        try {
            const result = await populateTraces.mutateAsync({
                queueId,
                traceFilter: Object.keys(filter).length > 0 ? JSON.stringify(filter) : undefined,
                maxItems,
            })
            const count = (result as any)?.addedCount ?? 0
            toast.success(`Added ${count} trace${count !== 1 ? 's' : ''} to the queue`)
            setOpen(false)
            resetForm()
        } catch {
            toast.error('Failed to populate from traces')
        }
    }

    const handleSubmitDataset = async () => {
        if (!datasetId) {
            toast.error('Please select a dataset')
            return
        }

        try {
            const result = await populateDataset.mutateAsync({
                queueId,
                datasetId,
                maxItems: datasetMaxItems,
            })
            if (result.addedCount === 0) {
                toast.warning('No items with linked traces found in this dataset')
            } else {
                toast.success(`Added ${result.addedCount} item${result.addedCount !== 1 ? 's' : ''} to the queue`)
            }
            setOpen(false)
            resetForm()
        } catch {
            toast.error('Failed to populate from dataset')
        }
    }

    return (
        <>
            <Button variant="outline" onClick={() => setOpen(true)}>
                Populate Queue
            </Button>
            <Sheet open={open} onOpenChange={setOpen}>
                <SheetContent side="right" className="min-w-[480px]">
                    <SheetHeader>
                        <SheetTitle>Populate Queue</SheetTitle>
                        <SheetDescription className="text-white/60 light:text-black/60 mt-1 text-xs">
                            Add items to this annotation queue from traces or datasets.
                        </SheetDescription>
                    </SheetHeader>
                    <SheetBody>
                        <Tabs value={tab} onValueChange={setTab}>
                            <TabsList className="w-full">
                                <TabsTrigger value="traces" className="flex-1">From Traces</TabsTrigger>
                                <TabsTrigger value="dataset" className="flex-1">From Dataset</TabsTrigger>
                            </TabsList>
                            <TabsContent value="traces">
                                <div className="grid gap-4 py-4">
                                    <div className="grid gap-2">
                                        <Label>Model</Label>
                                        <Select value={model} onValueChange={setModel}>
                                            <SelectTrigger>
                                                <SelectValue placeholder="All models" />
                                            </SelectTrigger>
                                            <SelectContent>
                                                <SelectItem value="all">All models</SelectItem>
                                                {modelOptions.map((opt) => (
                                                    <SelectItem key={opt} value={opt}>{opt}</SelectItem>
                                                ))}
                                            </SelectContent>
                                        </Select>
                                    </div>
                                    <div className="grid gap-2">
                                        <Label>Provider</Label>
                                        <Select value={provider} onValueChange={setProvider}>
                                            <SelectTrigger>
                                                <SelectValue placeholder="All providers" />
                                            </SelectTrigger>
                                            <SelectContent>
                                                <SelectItem value="all">All providers</SelectItem>
                                                {providerOptions.map((opt) => (
                                                    <SelectItem key={opt} value={opt}>{opt}</SelectItem>
                                                ))}
                                            </SelectContent>
                                        </Select>
                                    </div>
                                    <div className="grid gap-2">
                                        <Label>Status</Label>
                                        <Select value={statusCode} onValueChange={setStatusCode}>
                                            <SelectTrigger>
                                                <SelectValue placeholder="Any status" />
                                            </SelectTrigger>
                                            <SelectContent>
                                                <SelectItem value="all">Any status</SelectItem>
                                                <SelectItem value="OK">OK</SelectItem>
                                                <SelectItem value="ERROR">Error</SelectItem>
                                            </SelectContent>
                                        </Select>
                                    </div>
                                    <div className="grid gap-2">
                                        <Label>Max items</Label>
                                        <Input
                                            type="number"
                                            min={1}
                                            max={1000}
                                            value={maxItems}
                                            onChange={(e: React.ChangeEvent<HTMLInputElement>) => setMaxItems(Number(e.target.value) || 100)}
                                        />
                                    </div>
                                </div>
                                <div className="flex justify-end gap-3 mt-6 border-t border-brand-main-700/60 pt-4">
                                    <Button variant="outline" onClick={() => setOpen(false)}>Cancel</Button>
                                    <Button onClick={handleSubmitTraces} disabled={isPending}>
                                        {populateTraces.isPending ? 'Adding...' : 'Add Traces'}
                                    </Button>
                                </div>
                            </TabsContent>
                            <TabsContent value="dataset">
                                <div className="grid gap-4 py-4">
                                    <div className="grid gap-2">
                                        <Label>Dataset</Label>
                                        <Select value={datasetId} onValueChange={setDatasetId}>
                                            <SelectTrigger>
                                                <SelectValue placeholder="Select a dataset" />
                                            </SelectTrigger>
                                            <SelectContent>
                                                {(datasets ?? []).map((ds: any) => (
                                                    <SelectItem key={ds.id} value={ds.id}>
                                                        {ds.name}
                                                    </SelectItem>
                                                ))}
                                            </SelectContent>
                                        </Select>
                                    </div>
                                    <div className="grid gap-2">
                                        <Label>Max items</Label>
                                        <Input
                                            type="number"
                                            min={1}
                                            max={1000}
                                            value={datasetMaxItems}
                                            onChange={(e: React.ChangeEvent<HTMLInputElement>) => setDatasetMaxItems(Number(e.target.value) || 1000)}
                                        />
                                    </div>
                                    <p className="text-xs text-brand-main-300">
                                        Only dataset items with linked traces will be added.
                                    </p>
                                </div>
                                <div className="flex justify-end gap-3 mt-6 border-t border-brand-main-700/60 pt-4">
                                    <Button variant="outline" onClick={() => setOpen(false)}>Cancel</Button>
                                    <Button onClick={handleSubmitDataset} disabled={isPending || !datasetId}>
                                        {populateDataset.isPending ? 'Adding...' : 'Add from Dataset'}
                                    </Button>
                                </div>
                            </TabsContent>
                        </Tabs>
                    </SheetBody>
                </SheetContent>
            </Sheet>
        </>
    )
}

export const EvaluationsAnnotationQueuesDetailActions: ActionGroup[] = [
    {
        title: <QueueBreadcrumb />,
    },
    {
        actions: [
            {
                type: 'custom',
                key: 'populate-queue',
                label: 'Populate Queue',
                component: PopulateButton,
            },
            {
                type: 'custom',
                key: 'start-annotating',
                label: 'Start Annotating',
                component: StartAnnotatingButton,
            },
        ],
    },
]
