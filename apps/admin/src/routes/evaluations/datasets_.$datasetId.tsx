import { useMemo, useState } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { usePlaygroundStore, type PlaygroundRole } from '@/stores/playground-store'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { useDataset, useDatasetItems, useDeleteDatasetItem } from '@/hooks/evaluations/use-datasets'
import { usePermissions } from '@/hooks/auth'
import { usePermissionSet } from '@/hooks/authz/use-permission-set'
import { ui } from '@everstack/ui'
import { Button, Loader } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { Database, FileText, GitBranch, CheckCircle, Upload } from 'lucide-react'
import { ResponsiveTable, type ColumnConfig, type RowAction } from '@/ui/table'
import { DatasetFileImport } from '@/components/evaluations/dataset-file-import'
import { DatasetFileExport } from '@/components/evaluations/dataset-file-export'

const {
    Card,
    CardContent,
} = ui

export const Route = createFileRoute('/evaluations/datasets_/$datasetId')({
    component: DatasetDetailPage,
})

function MetricCard({
    icon,
    label,
    value,
}: {
    icon: React.ReactNode
    label: string
    value: string | number
}) {
    return (
        <Card className="border-brand-main-600 bg-brand-main-900/50 rounded">
            <CardContent>
                <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-2 min-w-0">
                        <div className="p-1.5 rounded bg-brand-secondary-600/20 border border-brand-secondary-500/30">
                            <div className="text-brand-secondary-300">{icon}</div>
                        </div>
                        <div className="min-w-0">
                            <div className="text-xs text-white uppercase tracking-wide truncate">
                                {label}
                            </div>
                        </div>
                    </div>
                    <div className="text-sm font-semibold text-white">
                        {value}
                    </div>
                </div>
            </CardContent>
        </Card>
    )
}

function DatasetDetailPage() {
    const gate = useFeatureGate(FeatureKey.EVALUATIONS)

    if (gate.isBlocked) {
        return (
            <FeatureGateBanner
                featureName="Datasets"
                description="Create and manage evaluation datasets with input/expected output pairs."
                requiredTier="Pro"
                upgradeUrl={gate.upgradeUrl}
                isCE={gate.isCE}
            />
        )
    }

    return <DatasetDetailPageContent />
}

function DatasetDetailPageContent() {
    const { datasetId } = Route.useParams()
    const { data: dataset, isLoading: datasetLoading } = useDataset(datasetId)
    const { data: items, isLoading: itemsLoading } = useDatasetItems(datasetId)
    const deleteItemMutation = useDeleteDatasetItem()

    // Editing a dataset's items requires resource:edit on the dataset — coarse
    // role for members+, or a fine-grained editor/manager grant for shared users.
    const { can } = usePermissions()
    const { permissions } = usePermissionSet([
        { permission: 'resource:edit' as const, object: `dataset:${datasetId}` },
    ])
    const canEdit =
        can('resource:edit') || permissions.has('resource:edit', `dataset:${datasetId}`)
    const [importOpen, setImportOpen] = useState(false)
    const navigate = useNavigate()
    const loadConversation = usePlaygroundStore((s) => s.loadConversation)

    const columns: ColumnConfig<any>[] = useMemo(() => [
        {
            id: 'input',
            header: 'Input',
            width: 350,
            minWidth: 200,
            render: (item: any) => (
                <span className="truncate font-mono text-xs text-white">
                    {JSON.stringify(item.input)}
                </span>
            ),
        },
        {
            id: 'expectedOutput',
            header: 'Expected Output',
            width: 300,
            minWidth: 150,
            render: (item: any) => (
                <span className="truncate font-mono text-xs text-white/60">
                    {item.expectedOutput ? JSON.stringify(item.expectedOutput) : '-'}
                </span>
            ),
        },
        {
            id: 'source',
            header: 'Source',
            width: 100,
            minWidth: 80,
            render: (item: any) => (
                item.sourceTraceId ? (
                    <span className="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium bg-blue-500/15 text-blue-400">
                        trace
                    </span>
                ) : (
                    <span className="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium bg-white/10 text-white/45">
                        manual
                    </span>
                )
            ),
        },
    ], [])

    const rowActions: RowAction<any>[] = useMemo(() => canEdit ? [
        {
            label: 'Try in playground',
            onClick: (item: any) => {
                const input = item.input ?? {}
                const roles = new Set(['system', 'user', 'assistant'])
                const messages = Array.isArray(input.messages)
                    ? input.messages
                          .map((m: any) => ({
                              role: (roles.has(m?.role) ? m.role : 'user') as PlaygroundRole,
                              text:
                                  typeof m?.content === 'string'
                                      ? m.content
                                      : JSON.stringify(m?.content ?? ''),
                          }))
                          .filter((m: { text: string }) => m.text)
                    : [
                          {
                              role: 'user' as PlaygroundRole,
                              text: JSON.stringify(input, null, 2),
                          },
                      ]
                loadConversation({ messages })
                navigate({ to: '/evaluations/playground' })
            },
        },
        {
            label: 'Delete',
            variant: 'destructive' as const,
            onClick: (item: any) => {
                if (!confirm('Delete this dataset item?')) return
                deleteItemMutation.mutate(item.id)
            },
        },
    ] : [], [deleteItemMutation, canEdit, loadConversation, navigate])

    if (datasetLoading) {
        return (
            <div className="flex-1 flex items-center justify-center">
                <Loader loaderText="Loading dataset..." />
            </div>
        )
    }

    if (!dataset) {
        return (
            <div className="flex flex-col flex-1 items-center justify-center text-white/70 gap-4">
                <div className="text-center flex flex-col justify-center items-center space-y-2">
                    <span className="bg-brand-secondary-200 rounded-md p-2 inline-block mb-4">
                        <Iconify.Icon icon="heroicons:circle-stack" className="size-10 text-brand-secondary-700" />
                    </span>
                    <h3 className="text-lg font-medium text-white">Dataset not found</h3>
                    <p className="text-sm w-2/3 mb-4 text-center text-white/60">
                        The dataset you're looking for doesn't exist or has been deleted.
                    </p>
                </div>
            </div>
        )
    }

    const itemCount = items?.length ?? 0
    const manualCount = items?.filter((i: any) => !i.sourceTraceId).length ?? 0
    const traceCount = items?.filter((i: any) => i.sourceTraceId).length ?? 0
    const withExpectedOutput = items?.filter((i: any) => i.expectedOutput).length ?? 0

    return (
        <div className="flex flex-col h-full w-full overflow-hidden">
            {/* Compact stat cards */}
            <div className="flex-shrink-0 p-3 space-y-3">
                {/* Actions */}
                <div className="flex items-center justify-end gap-2">
                    {canEdit && (
                        <Button variant="outline" size="sm" onClick={() => setImportOpen(true)}>
                            <Upload className="w-3.5 h-3.5 mr-1.5" />
                            Import
                        </Button>
                    )}
                    <DatasetFileExport items={items ?? []} datasetName={dataset?.name} />
                </div>

                {/* Metric cards */}
                <div className="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-4 gap-2">
                    <MetricCard
                        icon={<Database className="h-4 w-4" />}
                        label="Total Items"
                        value={itemCount}
                    />
                    <MetricCard
                        icon={<FileText className="h-4 w-4" />}
                        label="Manual"
                        value={manualCount}
                    />
                    <MetricCard
                        icon={<GitBranch className="h-4 w-4" />}
                        label="From Traces"
                        value={traceCount}
                    />
                    <MetricCard
                        icon={<CheckCircle className="h-4 w-4" />}
                        label="With Expected"
                        value={withExpectedOutput}
                    />
                </div>
            </div>

            {/* Table */}
            {itemsLoading ? (
                <div className="flex-1 flex items-center justify-center">
                    <Loader loaderText="Loading items..." />
                </div>
            ) : (
                <ResponsiveTable
                    columns={columns}
                    data={items ?? []}
                    enableResizing={true}
                    minTableWidth="100%"
                    rowKey={(item: any) => item.id}
                    rowActions={rowActions}
                    emptyMessage={
                        <div className="flex flex-col items-center justify-center gap-3">
                            <span className="bg-brand-secondary-200 rounded-md p-2 inline-block">
                                <Iconify.Icon icon="heroicons:inbox" className="size-8 text-brand-secondary-700" />
                            </span>
                            <p className="text-sm text-white/40">No items yet. Add items manually or import from traces.</p>
                        </div>
                    }
                />
            )}

            <DatasetFileImport
                datasetId={datasetId}
                open={importOpen}
                onOpenChange={setImportOpen}
            />
        </div>
    )
}
