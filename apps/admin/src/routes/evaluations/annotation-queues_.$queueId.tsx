import { useMemo, useState, type ReactNode } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { useAnnotationQueue, useQueueItems, useQueueStats } from '@/hooks/evaluations/use-annotations'
import { Button } from '@everstack/ui/components'
import { SkelLine, SkelRows } from '@everstack/ui/rows'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { usePermissions } from '@/hooks/auth'
import { PopulateQueueSheet } from '@/components/evaluations/populate-queue-sheet'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { DetailHeading, PrimaryAction, QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { ListPlus, PenLine } from 'lucide-react'

export const Route = createFileRoute('/evaluations/annotation-queues_/$queueId')({
    component: AnnotationQueueDetailPage,
})

/**
 * The queue's counts in one summary card, a figure per cell. While the
 * stats load only the figures are placeholders; the labels render for real.
 */
function QueueFigures({ figures }: { figures: Array<{ label: string; value?: ReactNode }> }) {
    return (
        <dl className="es-raised grid grid-cols-2 overflow-hidden rounded-[10px] md:grid-cols-4">
            {figures.map((f) => (
                <div key={f.label} className="min-w-0 px-4 py-3 shadow-[inset_-0.5px_-0.5px_0_var(--es-edge)]">
                    <dt className="truncate text-xs text-brand-main-400">{f.label}</dt>
                    <dd className="mt-1 text-[15px] font-medium tabular-nums text-brand-main-50">
                        {f.value === undefined ? <SkelLine className="my-1.5 w-10" /> : f.value}
                    </dd>
                </div>
            ))}
        </dl>
    )
}

const ITEM_STATUS_ENUM_TO_KEY: Record<number, string> = {
    0: 'pending',    // UNSPECIFIED
    1: 'pending',    // PENDING
    2: 'in_progress', // IN_PROGRESS
    3: 'completed',  // COMPLETED
    4: 'skipped',    // SKIPPED
}

function itemStatusBadge(status: string | number) {
    const map: Record<string, { className: string; label: string }> = {
        pending: { className: 'bg-warning-surface-strong text-warning', label: 'Pending' },
        in_progress: { className: 'bg-info-surface-strong text-info', label: 'In progress' },
        completed: { className: 'bg-success-surface-strong text-success', label: 'Completed' },
        skipped: { className: 'bg-[var(--es-hover)] text-brand-main-300', label: 'Skipped' },
    }
    const key = typeof status === 'number' ? ITEM_STATUS_ENUM_TO_KEY[status] ?? 'pending' : status?.toLowerCase()
    const s = map[key] ?? map.pending
    return (
        <span className={`shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium ${s.className}`}>
            {s.label}
        </span>
    )
}

const FIGURE_LABELS = ['Total items', 'Pending', 'Completed', 'Skipped'] as const

function AnnotationQueueDetailPage() {
    const gate = useFeatureGate(FeatureKey.EVALUATIONS)

    if (gate.isBlocked) {
        return (
            <FeatureGateBanner
                featureName="Annotation Queues"
                description="Human review queues for data labeling and quality assurance."
                requiredTier="Pro"
                upgradeUrl={gate.upgradeUrl}
                isCE={gate.isCE}
            />
        )
    }

    return <AnnotationQueueDetailPageContent />
}

function AnnotationQueueDetailPageContent() {
    const { queueId } = Route.useParams()
    const { data: queue, isLoading: queueLoading } = useAnnotationQueue(queueId)
    const { data: items, isLoading: itemsLoading } = useQueueItems(queueId)
    const { data: stats, isLoading: statsLoading } = useQueueStats(queueId)

    const columns: ColumnConfig<any>[] = useMemo(() => [
        {
            id: 'traceId',
            header: 'Trace ID',
            width: 180,
            minWidth: 120,
            render: (item: any) => (
                <span className="truncate font-mono text-xs text-white light:text-brand-main-50">
                    {item.traceId?.substring(0, 12) ?? '-'}...
                </span>
            ),
        },
        {
            id: 'status',
            header: 'Status',
            width: 110,
            minWidth: 90,
            render: (item: any) => itemStatusBadge(item.status),
        },
        {
            id: 'annotator',
            header: 'Annotator',
            width: 150,
            minWidth: 100,
            render: (item: any) => (
                <span className="truncate text-xs text-brand-main-100">
                    {item.annotatorId || '-'}
                </span>
            ),
        },
        {
            id: 'scores',
            header: 'Scores',
            width: 220,
            minWidth: 120,
            render: (item: any) => (
                <span className="text-xs text-brand-main-300">
                    {item.scores && Object.keys(item.scores).length > 0
                        ? Object.entries(item.scores).map(([k, v]) => `${k}: ${v}`).join(', ')
                        : '-'}
                </span>
            ),
        },
        {
            id: 'annotatedAt',
            header: 'Annotated at',
            width: 160,
            minWidth: 140,
            render: (item: any) => (
                <span className="truncate text-xs text-brand-main-100">
                    {item.annotatedAt ? new Date(item.annotatedAt).toLocaleString() : '-'}
                </span>
            ),
        },
    ], [])

    const navigate = useNavigate()
    const { can } = usePermissions()
    const canPopulate = can('resource:edit')
    const [populating, setPopulating] = useState(false)

    /** The page's one row: back to the queues, the queue, and its two actions. */
    const toolbar = (pending?: number): ReactNode => (
        <PageToolbar>
            <div className="min-w-0 flex-1 basis-0">
                <DetailHeading
                    backTo="/evaluations/annotation-queues"
                    backLabel="Queues"
                    title={(queue as any)?.name ?? queueId}
                    meta={pending !== undefined ? `${pending.toLocaleString()} to review` : undefined}
                />
            </div>
            {queue && canPopulate && (
                <button type="button" className={QUIET_BUTTON} onClick={() => setPopulating(true)}>
                    <ListPlus aria-hidden />
                    <span className="max-md:hidden">Populate</span>
                </button>
            )}
            {queue && (
                <PrimaryAction
                    label="Start annotating"
                    icon={<PenLine aria-hidden />}
                    className="h-7"
                    onClick={() =>
                        navigate({ to: '/evaluations/annotation-queues/$queueId/annotate', params: { queueId } })
                    }
                />
            )}
        </PageToolbar>
    )

    if (queueLoading) {
        return (
            <div className="flex h-full w-full flex-col overflow-hidden">
                {toolbar()}
                <div className="flex-shrink-0 p-3">
                    <QueueFigures figures={FIGURE_LABELS.map((label) => ({ label }))} />
                </div>
                <SkelRows count={4} label="Loading annotation queue" lead="none" lines={1} meta flush className="es-rule-b" />
            </div>
        )
    }

    if (!queue) {
        return (
            <div className="flex h-full w-full flex-col overflow-hidden">
                {toolbar()}
                <ListEmpty icon="heroicons:clipboard-document-check" title="Queue not found">
                    This annotation queue does not exist or has been deleted.
                </ListEmpty>
            </div>
        )
    }

    const counts = stats as any
    const count = (n: number | undefined) => (n ?? (statsLoading ? undefined : 0))?.toLocaleString()
    const figures = [
        { label: FIGURE_LABELS[0], value: count(counts?.totalItems) },
        { label: FIGURE_LABELS[1], value: count(counts?.pendingItems) },
        { label: FIGURE_LABELS[2], value: count(counts?.completedItems) },
        { label: FIGURE_LABELS[3], value: count(counts?.skippedItems) },
    ]
    const pendingItems = counts?.pendingItems ?? 0

    return (
        <div className="flex flex-col h-full w-full overflow-hidden">
            {toolbar(statsLoading ? undefined : pendingItems)}
            <PopulateQueueSheet queueId={queueId} open={populating} onOpenChange={setPopulating} />
            <div className="flex-shrink-0 p-3">
                <QueueFigures figures={figures} />
            </div>

            {itemsLoading ? (
                <SkelRows count={4} label="Loading queue items" lead="none" lines={1} meta trail="text" flush className="es-rule-b" />
            ) : (items ?? []).length === 0 ? (
                <ListEmpty
                    icon="heroicons:inbox"
                    title="No items in this queue"
                    action={canPopulate ? <Button onClick={() => setPopulating(true)}>Populate</Button> : undefined}
                >
                    Add traces to the queue to start reviewing them.
                </ListEmpty>
            ) : (
                <ResponsiveTable
                    columns={columns}
                    data={items ?? []}
                    enableResizing={true}
                    minTableWidth="100%"
                    rowKey={(item: any) => item.id}
                />
            )}
        </div>
    )
}
