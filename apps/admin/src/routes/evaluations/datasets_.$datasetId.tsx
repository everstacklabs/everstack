import { useEffect, useState } from 'react'
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import { usePlaygroundStore } from '@/stores/playground-store'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import {
  useDataset,
  useExamplePage,
  useDatasetVersions,
  useDeleteDataset,
  useDeleteDatasetItem,
} from '@/hooks/evaluations/use-datasets'
import { usePermissions } from '@/hooks/auth'
import { usePermissionSet } from '@/hooks/authz/use-permission-set'
import { Button, toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { ui } from '@everstack/ui'
import { ResponsiveTable, type ColumnConfig, type RowAction } from '@/ui/table'
import { formatTimestamp } from '@everstack/utils/functions/index'
import {
  Code2,
  Copy,
  ExternalLink,
  Play,
  Trash2,
  Download,
  Pencil,
  History,
  Settings2,
  ArrowLeft,
  ArrowRight,
  UploadCloud,
} from 'lucide-react'
import { highlightCode } from '@/lib/shiki'
import { z } from 'zod'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import {
  DetailHeading,
  ToolbarSearch,
  QUIET_BUTTON,
  OverflowMenu,
  PrimaryAction,
  QuietIconButton,
  type OverflowAction,
} from '@/components/layout/shell/toolbar-controls'
import { ImportFromTracesButton } from '@/components/evaluations/dataset-item-actions'
import {
  ExampleSheet,
  type ExampleDraft,
} from '@/components/evaluations/example-sheet'
import { DatasetSettings } from '@/components/evaluations/dataset-settings'
import {
  exportExamples,
  exampleConversation,
} from '@/components/evaluations/examples'
import { Picker } from '@/components/evaluations/definition-fields'
import { inputPreview, readable } from '@/components/evaluations/results'
import { countLabel } from '@/components/evaluations/outcomes'
import { useEvaluations } from '@/hooks/evaluations/use-evals'
import { type DatasetItem, listDatasetItems } from '@/server/datasets'
import { FeatureGatedError } from '@/components/ee/feature-gated-error'
import { replayBlock } from '@/lib/replay-privacy'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import {
  SlidingTabsList,
  SEGMENTED_LIST_CLASS,
} from '@/components/layout/shell/sliding-tabs'

const { Tabs, TabsTrigger } = ui

/** The raised card the console's pages use. */
const CARD = 'es-raised rounded-[10px]'
/** A neutral tag: where an item came from. */
const SOURCE_TAG =
  'shrink-0 rounded border border-[var(--es-edge)] bg-[var(--es-hover)] px-1.5 py-0.5 text-[11px] font-medium text-brand-main-200'

const DATASETS_DOCS_URL =
  'https://docs.everstack.ai/getting-started/evaluations/datasets'

type SdkExample = {
  id: 'node' | 'python' | 'go'
  label: string
  language: string
  docsUrl: string
  code: string
}

const SDK_EXAMPLES: SdkExample[] = [
  {
    id: 'node',
    label: 'Node',
    language: 'typescript',
    docsUrl: DATASETS_DOCS_URL,
    code: `const dataset = await client.datasets.create({
  name: "support-regression",
  description: "Regression dataset for support responses",
})

const datasetId = dataset.dataset?.id

await client.datasets.items.createBatch({
  datasetId,
  items: [
    {
      input: { query: "How do I reset my password?" },
      expectedOutput: { answer: "Send the reset link." },
    },
    {
      input: { query: "How do I update billing info?" },
      expectedOutput: { answer: "Open billing settings." },
    },
  ],
})`,
  },
  {
    id: 'python',
    label: 'Python',
    language: 'python',
    docsUrl: DATASETS_DOCS_URL,
    code: `dataset = client.datasets.create(
    name="support-regression",
    description="Regression dataset for support responses",
)

dataset_id = dataset["dataset"]["id"]

client.datasets.items.create_batch(
    dataset_id,
    items=[
        {
            "input": {"query": "How do I reset my password?"},
            "expected_output": {"answer": "Send the reset link."},
        },
        {
            "input": {"query": "How do I update billing info?"},
            "expected_output": {"answer": "Open billing settings."},
        },
    ],
)`,
  },
  {
    id: 'go',
    label: 'Go',
    language: 'go',
    docsUrl: DATASETS_DOCS_URL,
    code: `dataset, err := client.Datasets.Create(ctx, map[string]any{
  "name": "support-regression",
  "description": "Regression dataset for support responses",
})
if err != nil {
  return err
}

datasetID := dataset["dataset"].(map[string]any)["id"].(string)

_, err = client.Datasets.Items.CreateBatch(ctx, datasetID, map[string]any{
  "items": []map[string]any{
    {
      "input": map[string]any{"query": "How do I reset my password?"},
      "expected_output": map[string]any{"answer": "Send the reset link."},
    },
    {
      "input": map[string]any{"query": "How do I update billing info?"},
      "expected_output": map[string]any{"answer": "Open billing settings."},
    },
  },
})
if err != nil {
  return err
}`,
  },
]

export const Route = createFileRoute('/evaluations/datasets_/$datasetId')({
  component: DatasetDetailPage,
  validateSearch: z.object({
    search: z.string().optional().catch(undefined),
    version: z.string().optional(),
  }),
})

function ShikiCodeBlock({
  code,
  language,
}: {
  code: string
  language: string
}) {
  const [highlighted, setHighlighted] = useState<{
    innerHtml: string
    codeClass: string
  } | null>(null)

  useEffect(() => {
    let cancelled = false
    setHighlighted(null)
    void highlightCode(code, language).then((result) => {
      if (!cancelled) setHighlighted(result)
    })
    return () => {
      cancelled = true
    }
  }, [code, language])

  return (
    <pre className="max-h-[340px] overflow-auto rounded-md border border-[var(--es-edge)] bg-[var(--es-control-bg)] p-4 text-xs leading-relaxed text-brand-main-200">
      {highlighted ? (
        <code
          className={highlighted.codeClass}
          dangerouslySetInnerHTML={{ __html: highlighted.innerHtml }}
        />
      ) : (
        <code className={`language-${language}`}>{code}</code>
      )}
    </pre>
  )
}

function EmptyDatasetDropzone({ onFile }: { onFile: (file: File) => void }) {
  const [isDragging, setIsDragging] = useState(false)
  const [selectedSdk, setSelectedSdk] = useState<SdkExample['id']>('node')
  const selectedExample =
    SDK_EXAMPLES.find((example) => example.id === selectedSdk) ??
    SDK_EXAMPLES[0]

  const handleFiles = (files: FileList | null) => {
    const file = files?.[0]
    if (!file) return
    onFile(file)
  }

  const copySdkExample = async () => {
    await navigator.clipboard.writeText(selectedExample.code)
    toast.success(`Copied ${selectedExample.label} example`)
  }

  return (
    <div className="flex-1 overflow-y-auto p-4 pb-10 scrollbar-macos md:p-6">
      <div className="grid w-full gap-4 lg:grid-cols-[minmax(0,1.15fr)_minmax(420px,0.85fr)]">
        <label
          onDragOver={(e) => {
            e.preventDefault()
            setIsDragging(true)
          }}
          onDragLeave={(e) => {
            e.preventDefault()
            setIsDragging(false)
          }}
          onDrop={(e) => {
            e.preventDefault()
            setIsDragging(false)
            handleFiles(e.dataTransfer.files)
          }}
          className={`flex min-h-[420px] w-full cursor-pointer flex-col items-center justify-center rounded-[10px] border border-dashed px-8 text-center transition-colors ${
            isDragging
              ? 'border-[var(--es-edge-strong)] bg-[var(--es-hover)]'
              : 'border-[var(--es-edge)] hover:border-[var(--es-edge-strong)]'
          }`}
        >
          <input
            type="file"
            accept=".csv,.json,.jsonl,.ndjson"
            className="hidden"
            onChange={(e) => handleFiles(e.target.files)}
          />
          <div className="mb-4 flex h-12 w-12 items-center justify-center rounded-lg bg-[var(--es-control-bg)] text-brand-main-300">
            <UploadCloud className="h-6 w-6" />
          </div>
          <div className="text-sm font-medium text-brand-main-50">
            Drop a CSV, JSON or JSONL file
          </div>
          <div className="mt-1 text-xs text-brand-main-300">
            Use an <span className="font-mono">input</span> column. The{' '}
            <span className="font-mono">expected_output</span> column is
            optional.
          </div>
        </label>

        <div className={`${CARD} flex min-h-[420px] flex-col`}>
          <div className="flex items-center justify-between gap-3 border-b border-[var(--es-edge)] px-4 py-3">
            <div className="flex min-w-0 items-center gap-2">
              <Code2 className="h-3.5 w-3.5 text-brand-main-300" />
              <span className="truncate text-xs font-medium text-brand-main-50">
                SDK examples
              </span>
            </div>
            <div className="flex items-center gap-2">
              <Button variant="outline" asChild>
                <a
                  href={selectedExample.docsUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  <ExternalLink className="h-3 w-3" />
                  Docs
                </a>
              </Button>
              <Button variant="outline" onClick={copySdkExample}>
                <Copy className="h-3 w-3" />
                Copy
              </Button>
            </div>
          </div>
          <div className="space-y-4 p-4">
            <Tabs
              value={selectedSdk}
              onValueChange={(value) =>
                setSelectedSdk(value as SdkExample['id'])
              }
            >
              <SlidingTabsList
                className={`${SEGMENTED_LIST_CLASS} grid w-full grid-cols-3`}
              >
                {SDK_EXAMPLES.map((example) => (
                  <TabsTrigger
                    key={example.id}
                    value={example.id}
                    className="py-1 text-xs transition-colors"
                  >
                    {example.label}
                  </TabsTrigger>
                ))}
              </SlidingTabsList>
            </Tabs>
            <ShikiCodeBlock
              code={selectedExample.code}
              language={selectedExample.language}
            />
          </div>
        </div>
      </div>
    </div>
  )
}

function DatasetDetailPage() {
  const { datasetId } = Route.useParams()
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

  return <DatasetDetailPageContent key={datasetId} />
}

const {
  AlertDialog,
  AlertDialogContent,
  AlertDialogTitle,
  AlertDialogDescription,
  AlertDialogCancel,
  AlertDialogAction,
  AlertDialogFooter,
} = ui
const pageSize = 25

function DatasetDetailPageContent() {
  const { datasetId } = Route.useParams()
  const { version = '', search: legacyQuery } = Route.useSearch()
  const navigate = useNavigate()
  const setSearch = Route.useNavigate()
  const details = useDataset(datasetId)
  const dataset = details.data
  const versions = useDatasetVersions(datasetId)
  const pinned = versions.data?.find((v) => v.id === version)
  const saved = useEvaluations(datasetId)
  const evaluations =
    saved.data?.pages.flatMap((page) => page.evaluations) ?? []
  const [search, setQuery] = useState(legacyQuery ?? '')
  const [term, setTerm] = useState(search)
  const [offset, setOffset] = useState(0)
  const [draft, setDraft] = useState<ExampleDraft>()
  const [settings, setSettings] = useState<'settings' | 'version'>()
  const [confirm, setConfirm] = useState<DatasetItem | 'archive'>()
  const [exporting, setExporting] = useState(false)
  const archive = useDeleteDataset()
  const remove = useDeleteDatasetItem()
  const { can } = usePermissions()
  const { permissions } = usePermissionSet([
    { permission: 'resource:edit', object: `dataset:${datasetId}` },
  ])
  const canEdit =
    can('resource:edit') ||
    permissions.has('resource:edit', `dataset:${datasetId}`)
  const writable = canEdit && !version
  const query = useExamplePage(datasetId, version, term, offset, pageSize)
  const rows = query.data?.items ?? []
  const total = query.data?.total ?? 0
  const size = version ? pinned?.itemCount : dataset?.itemCount
  const changeVersion = (next: string) => {
    setOffset(0)
    setQuery('')
    setTerm('')
    void setSearch({ search: { version: next || undefined } })
  }
  useEffect(() => {
    const id = setTimeout(() => {
      setTerm(search.trim())
      setOffset(0)
    }, 250)
    return () => clearTimeout(id)
  }, [search])
  useEffect(() => {
    if (query.data && offset > 0 && offset >= total)
      setOffset(Math.max(0, Math.floor((total - 1) / pageSize) * pageSize))
  }, [offset, total, query.data])
  useEffect(() => {
    setOffset(0)
    setDraft(undefined)
  }, [version])
  const describe = (err: unknown) =>
    toast.error(
      err instanceof Error ? err.message : 'Could not complete this action.',
    )
  const download = async () => {
    setExporting(true)
    try {
      const items = await exportExamples(datasetId, version, listDatasetItems)
      if (!items.length) throw new Error('There are no examples to download.')
      const json = JSON.stringify(items, null, 2)
      const a = document.createElement('a')
      const url = URL.createObjectURL(
        new Blob([json], { type: 'application/json' }),
      )
      a.href = url
      a.download = `dataset-${datasetId}${pinned ? `-v${pinned.versionNumber}` : ''}.json`
      document.body.appendChild(a)
      a.click()
      a.remove()
      setTimeout(() => URL.revokeObjectURL(url), 1000)
    } catch (e) {
      describe(e)
    } finally {
      setExporting(false)
    }
  }
  const tryExample = (item: DatasetItem) => {
    usePlaygroundStore.getState().stageConversation(exampleConversation(item))
    void navigate({ to: '/evaluations/playground' })
  }
  const view = (item: DatasetItem) => setDraft({ item, readOnly: !writable })
  const createEval = () =>
    void navigate({
      to: '/evaluations/new',
      search: { dataset: datasetId, version: version || undefined },
    })
  const menu: OverflowAction[] = []
  if (writable)
    menu.push({
      key: 'version',
      label: 'Save version',
      icon: <History />,
      disabled: !size,
      onSelect: () => setSettings('version'),
    })
  menu.push({
    key: 'download',
    label: exporting ? 'Downloading…' : 'Download all examples',
    icon: <Download />,
    disabled: exporting || !size,
    onSelect: () => void download(),
  })
  if (canEdit)
    menu.push({
      key: 'edit',
      label: 'Edit dataset',
      icon: <Settings2 />,
      onSelect: () => setSettings('settings'),
    })
  if (can('resource:delete'))
    menu.push({
      key: 'archive',
      label: 'Archive dataset',
      icon: <Trash2 />,
      onSelect: () => setConfirm('archive'),
    })
  const columns: ColumnConfig<DatasetItem>[] = [
    {
      id: 'input',
      header: 'Input',
      width: 355,
      minWidth: 175,
      render: (item) => (
        <span className="truncate text-[13px] text-brand-main-50">
          {inputPreview(item.input).replace(/\s+/g, ' ')}
        </span>
      ),
    },
    {
      id: 'expected',
      header: 'Reference answer',
      width: 320,
      minWidth: 158,
      render: (item) => (
        <span className="truncate text-[13px] text-brand-main-300">
          {readable(item.expectedOutput).replace(/\s+/g, ' ') || 'No reference'}
        </span>
      ),
    },
    {
      id: 'source',
      header: 'Source',
      width: 112,
      minWidth: 85,
      render: (item) => (
        <span className={SOURCE_TAG}>
          {item.sourceTraceId
            ? 'Trace'
            : item.metadata?.generator === 'redteam'
              ? 'Safety case'
              : item.metadata?.generated
                ? 'Generated'
                : 'Example'}
        </span>
      ),
    },
    {
      id: 'created',
      header: version ? 'Saved' : 'Added',
      width: 155,
      minWidth: 115,
      render: (item) => (
        <span className="truncate text-xs text-brand-main-400">
          {item.createdAt ? formatTimestamp(item.createdAt) : 'Unknown'}
        </span>
      ),
    },
  ]
  const actions: RowAction<DatasetItem>[] = [
    {
      label: writable ? 'Edit example' : 'View example',
      icon: <Pencil />,
      onClick: view,
    },
    {
      label: 'Try in Playground',
      icon: <Play />,
      hidden: () => !can('resource:create'),
      onClick: tryExample,
    },
    {
      label: 'Open trace',
      icon: <ExternalLink />,
      hidden: (item) => !item.sourceTraceId,
      onClick: (item) =>
        void navigate({
          to: '/observability/traces',
          search: { trace: item.sourceTraceId },
        }),
    },
    {
      label: 'Copy input',
      icon: <Copy />,
      onClick: (item) =>
        void navigator.clipboard
          .writeText(JSON.stringify(item.input, null, 2))
          .then(() => toast.success('Input copied'), describe),
    },
    {
      label: 'Delete example',
      variant: 'destructive',
      icon: <Trash2 />,
      hidden: () => !writable,
      onClick: (item) => setConfirm(item),
    },
  ]
  const confirmAction = () => {
    if (!confirm) return
    if (confirm === 'archive')
      archive.mutate(datasetId, {
        onSuccess: () => {
          toast.success('Dataset archived')
          void navigate({ to: '/evaluations/datasets' })
        },
        onError: describe,
      })
    else
      remove.mutate(confirm.id, {
        onSuccess: () => {
          toast.success('Example deleted')
          setConfirm(undefined)
        },
        onError: describe,
      })
  }
  return (
    <div className="flex h-full w-full min-w-0 flex-col overflow-hidden">
      <PageToolbar>
        <div className="min-w-0 flex-1 basis-0">
          <DetailHeading
            backTo="/evaluations/datasets"
            backLabel="Datasets"
            title={dataset?.name || 'Dataset'}
            meta={size != null ? countLabel(size, 'example') : undefined}
          />
        </div>
        {dataset && (
          <>
            {writable && <ImportFromTracesButton />}
            {can('resource:create') && !!size && (
              <button
                type="button"
                className={QUIET_BUTTON}
                onClick={createEval}
              >
                <Play />
                New eval
              </button>
            )}
            {writable && (
              <PrimaryAction
                compact
                label="Add examples"
                className="h-7"
                onClick={() => setDraft({})}
              />
            )}
            <OverflowMenu actions={menu} label="Dataset actions" />
          </>
        )}
      </PageToolbar>
      {details.isPending ? (
        <SkelRows label="Loading dataset" count={6} />
      ) : details.error ? (
        <FeatureGatedError
          featureKey={FeatureKey.EVALUATIONS}
          featureName="Datasets"
          error={details.error}
          onRetry={details.refetch}
        />
      ) : !dataset ? (
        <ListEmpty icon="heroicons:circle-stack" title="Dataset not found">
          This dataset is unavailable.
        </ListEmpty>
      ) : (
        <>
          <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-[var(--es-edge)] px-4 py-2">
            <Picker
              value={version || 'active'}
              placeholder="Choose version"
              disabled={versions.isPending}
              onChange={(id) => changeVersion(id === 'active' ? '' : id)}
              options={[
                { id: 'active', label: 'Current examples' },
                ...(versions.data ?? []).map((v) => ({
                  id: v.id,
                  label: `v${v.versionNumber}${v.label ? ' · ' + v.label : ''} · ${countLabel(v.itemCount, 'example')}`,
                })),
              ]}
            />
            {writable && !!size && (
              <button
                type="button"
                className={QUIET_BUTTON}
                onClick={() => setSettings('version')}
              >
                <History />
                Save version
              </button>
            )}
            {pinned && (
              <span className="text-xs text-brand-main-400">
                Read only ·{' '}
                {pinned.createdAt && formatTimestamp(pinned.createdAt)}
              </span>
            )}
            {version && (
              <button
                type="button"
                className={QUIET_BUTTON}
                onClick={() => changeVersion('')}
              >
                Back to current
              </button>
            )}
            {versions.error && (
              <button
                className={QUIET_BUTTON}
                onClick={() => void versions.refetch()}
              >
                Retry version history
              </button>
            )}
            <div className="flex-1" />
            {(!!size || !!search) && (
              <ToolbarSearch
                label="Search examples"
                value={search}
                placeholder="Search examples"
                onChange={setQuery}
                compact
              />
            )}
          </div>
          {(pinned?.note || dataset.description || evaluations.length > 0) && (
            <div className="flex min-w-0 shrink-0 items-center gap-3 overflow-x-auto border-b border-[var(--es-edge)] px-4 py-2 text-xs text-brand-main-400 scrollbar-macos">
              {(pinned?.note || dataset.description) && (
                <span className="max-w-md truncate">
                  {pinned?.note || dataset.description}
                </span>
              )}
              {evaluations.length > 0 && (
                <span className="shrink-0">Used by</span>
              )}
              {evaluations.map((e) => (
                <Link
                  key={e.id}
                  to="/evaluations/$evaluationId"
                  params={{ evaluationId: e.id }}
                  className="max-w-52 shrink-0 truncate text-brand-main-200 underline underline-offset-2"
                >
                  {e.name}
                </Link>
              ))}
              {saved.hasNextPage && (
                <button
                  className={QUIET_BUTTON}
                  onClick={() => void saved.fetchNextPage()}
                >
                  Show more
                </button>
              )}
            </div>
          )}
          {version && !versions.isPending && !pinned ? (
            <ListEmpty
              icon="lucide:history"
              title="Version unavailable"
              action={
                <Button variant="outline" onClick={() => changeVersion('')}>
                  Open current examples
                </Button>
              }
            />
          ) : query.isPending ? (
            <SkelRows count={6} label="Loading examples" />
          ) : query.error ? (
            <FeatureGatedError
              featureKey={FeatureKey.EVALUATIONS}
              featureName="Datasets"
              error={query.error}
              onRetry={query.refetch}
            />
          ) : !total && term ? (
            <ListEmpty
              icon="lucide:search"
              title="No matching examples"
              action={
                <Button variant="outline" onClick={() => setQuery('')}>
                  Clear search
                </Button>
              }
            />
          ) : !total && writable ? (
            <EmptyDatasetDropzone
              onFile={(file) => setDraft({ tab: 'file', file })}
            />
          ) : !total ? (
            <ListEmpty
              icon="heroicons:circle-stack"
              title="No examples in this dataset"
            />
          ) : (
            <div className="flex min-h-0 flex-1 flex-col" {...replayBlock}>
              <ResponsiveTable
                tableId="evaluation-examples"
                columns={columns}
                data={rows}
                rowKey={(r) => r.id}
                minTableWidth="100%"
                onRowClick={view}
                rowActions={actions}
              />
              <div className="mt-auto flex shrink-0 items-center justify-between gap-2 border-t border-[var(--es-edge)] px-4 py-2 text-xs tabular-nums text-brand-main-300">
                <span>
                  {offset + 1}–{offset + rows.length} of{' '}
                  {countLabel(total, 'example')}
                </span>
                <div className="flex gap-1">
                  <QuietIconButton
                    label="Previous examples"
                    icon={<ArrowLeft />}
                    disabled={!offset}
                    onClick={() => setOffset(offset - pageSize)}
                  />
                  <QuietIconButton
                    label="Next examples"
                    icon={<ArrowRight />}
                    disabled={offset + rows.length >= total}
                    onClick={() => setOffset(offset + pageSize)}
                  />
                </div>
              </div>
            </div>
          )}
          {settings && (
            <DatasetSettings
              dataset={dataset}
              mode={settings}
              onClose={(id) => {
                setSettings(undefined)
                if (id) changeVersion(id)
              }}
            />
          )}
          {draft && (
            <ExampleSheet
              datasetId={datasetId}
              draft={draft}
              onClose={(changed) => {
                setDraft(undefined)
                if (changed && !draft.item) {
                  setOffset(0)
                  setQuery('')
                }
              }}
            />
          )}
          <AlertDialog
            open={!!confirm}
            onOpenChange={(v) => {
              if (!v) setConfirm(undefined)
            }}
          >
            <AlertDialogContent>
              <AlertDialogTitle>
                {confirm === 'archive' ? 'Archive dataset?' : 'Delete example?'}
              </AlertDialogTitle>
              <AlertDialogDescription>
                {confirm === 'archive'
                  ? 'This dataset will leave the library. Existing run history is preserved.'
                  : 'Remove this example from the current dataset. Saved versions and previous results stay intact.'}
              </AlertDialogDescription>
              <AlertDialogFooter>
                <AlertDialogCancel>Cancel</AlertDialogCancel>
                <AlertDialogAction
                  variant="destructive"
                  disabled={remove.isPending || archive.isPending}
                  onClick={(event) => {
                    event.preventDefault()
                    confirmAction()
                  }}
                >
                  {confirm === 'archive' ? 'Archive dataset' : 'Delete example'}
                </AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </>
      )}
    </div>
  )
}
