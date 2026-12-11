import { useEffect, useMemo, useState } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import {
  usePlaygroundStore,
  type PlaygroundRole,
} from '@/stores/playground-store'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import {
  useDataset,
  useDatasetItems,
  useCreateDatasetItem,
  useCreateDatasetItemBatch,
  useDeleteDatasetItem,
} from '@/hooks/evaluations/use-datasets'
import { usePermissions } from '@/hooks/auth'
import { usePermissionSet } from '@/hooks/authz/use-permission-set'
import { Button, toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { ui } from '@everstack/ui'
import { DatasetJsonEditorDropdown } from '@/components/evaluations/dataset-json-editor-dropdown'
import {
  evaluationErrorClass,
  evaluationSheetBodyClass,
  evaluationSheetContentClass,
  evaluationSheetSplitFooterClass,
} from '@/components/evaluations/evaluation-form'
import { ResponsiveTable, type ColumnConfig, type RowAction } from '@/ui/table'
import { formatTimestamp } from '@everstack/utils/functions/index'
import {
  Code2,
  Copy,
  ExternalLink,
  Play,
  Plus,
  Trash2,
  UploadCloud,
} from 'lucide-react'
import { highlightCode } from '@/lib/shiki'
import { z } from 'zod'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { DetailHeading, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { AddItemButton, ImportFromTracesButton } from '@/components/evaluations/dataset-item-actions'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { SlidingTabsList, SEGMENTED_LIST_CLASS } from '@/components/layout/shell/sliding-tabs'

const { Sheet, SheetContent, SheetFooter, SheetHeader, SheetTitle, SheetBody, Tabs, TabsTrigger } =
  ui

/** The raised card the console's pages use. */
const CARD = 'es-raised rounded-[10px]'
/** A neutral tag: where an item came from. */
const SOURCE_TAG = 'shrink-0 rounded border border-[var(--es-edge)] bg-[var(--es-hover)] px-1.5 py-0.5 text-[11px] font-medium text-brand-main-200'

const DATASETS_DOCS_URL =
  'https://docs.everstack.ai/getting-started/evaluations/datasets'

type ParsedItem = {
  input: Record<string, unknown>
  expectedOutput?: Record<string, unknown>
}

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
  }),
})

function hasJsonContent(value: unknown): boolean {
  if (value === null || value === undefined) return false
  if (Array.isArray(value)) return value.length > 0
  if (typeof value === 'object') return Object.keys(value).length > 0
  return true
}

function jsonText(value: unknown): string {
  if (!hasJsonContent(value)) return 'null'
  try {
    return JSON.stringify(value, null, 2)
  } catch {
    return String(value)
  }
}

function jsonPreview(value: unknown): string {
  if (!hasJsonContent(value)) return '-'
  try {
    return JSON.stringify(value)
  } catch {
    return String(value)
  }
}

function normalizeJsonObject(
  value: unknown,
  fallbackKey = 'text',
): Record<string, unknown> {
  if (value && typeof value === 'object' && !Array.isArray(value)) {
    return value as Record<string, unknown>
  }
  return { [fallbackKey]: value ?? '' }
}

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

function parseCSV(text: string): ParsedItem[] {
  const lines = text.trim().split('\n')
  if (lines.length < 2) return []

  const headers = lines[0]
    .split(',')
    .map((header) => header.trim().toLowerCase())
  const inputIdx = headers.findIndex((header) => header === 'input')
  const expectedIdx = headers.findIndex((header) =>
    ['expected_output', 'expectedoutput', 'expected'].includes(header),
  )

  if (inputIdx === -1) return []

  return lines.slice(1).flatMap((line) => {
    const cols = line.split(',').map((col) => col.trim())
    const rawInput = cols[inputIdx]
    if (!rawInput) return []

    let input: Record<string, unknown>
    try {
      input = normalizeJsonObject(JSON.parse(rawInput))
    } catch {
      input = { text: rawInput }
    }

    let expectedOutput: Record<string, unknown> | undefined
    if (expectedIdx !== -1 && cols[expectedIdx]) {
      try {
        expectedOutput = normalizeJsonObject(JSON.parse(cols[expectedIdx]))
      } catch {
        expectedOutput = { text: cols[expectedIdx] }
      }
    }

    return [{ input, expectedOutput }]
  })
}

function parseJSON(text: string): ParsedItem[] {
  const data = JSON.parse(text)
  const rows = Array.isArray(data) ? data : (data.items ?? data.data ?? [])
  return rows
    .filter((item: any) => item.input !== undefined)
    .map((item: any) => {
      const rawExpected =
        item.expectedOutput ?? item.expected_output ?? item.expected
      return {
        input:
          typeof item.input === 'string'
            ? { text: item.input }
            : normalizeJsonObject(item.input),
        expectedOutput:
          rawExpected === undefined
            ? undefined
            : typeof rawExpected === 'string'
              ? { text: rawExpected }
              : normalizeJsonObject(rawExpected),
      }
    })
}

function AddItemSheet({
  datasetId,
  open,
  onOpenChange,
}: {
  datasetId: string
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const createItemMutation = useCreateDatasetItem()
  const [inputJson, setInputJson] = useState('{}')
  const [expectedOutputJson, setExpectedOutputJson] = useState('{}')
  const [inputOpen, setInputOpen] = useState(false)
  const [expectedOutputOpen, setExpectedOutputOpen] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const reset = () => {
    setInputJson('{}')
    setExpectedOutputJson('{}')
    setInputOpen(false)
    setExpectedOutputOpen(false)
    setError(null)
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError(null)

    try {
      const input = normalizeJsonObject(JSON.parse(inputJson))
      const expectedOutput = expectedOutputJson.trim()
        ? normalizeJsonObject(JSON.parse(expectedOutputJson))
        : undefined
      await createItemMutation.mutateAsync({
        datasetId,
        input: input as any,
        expectedOutput: expectedOutput as any,
      })
      toast.success('Dataset item added')
      reset()
      onOpenChange(false)
    } catch (err) {
      if (err instanceof SyntaxError) {
        setError('Input and expected output must be valid JSON.')
        return
      }
      // A plan cap is shown inline with an Upgrade link, not as an error.
      if (isPlanLimitError(err)) return
      toast.error('Failed to add dataset item')
    }
  }

}

function EmptyDatasetDropzone({
  datasetId,
  onAddItem,
}: {
  datasetId: string
  onAddItem: () => void
}) {
  const batchMutation = useCreateDatasetItemBatch()
  const [isDragging, setIsDragging] = useState(false)
  const [selectedSdk, setSelectedSdk] = useState<SdkExample['id']>('node')
  const selectedExample =
    SDK_EXAMPLES.find((example) => example.id === selectedSdk) ??
    SDK_EXAMPLES[0]

  const importFile = (file: File) => {
    const reader = new FileReader()
    reader.onload = async () => {
      try {
        const text = String(reader.result ?? '')
        const isJson =
          file.name.endsWith('.json') || file.type === 'application/json'
        const items = isJson ? parseJSON(text) : parseCSV(text)
        if (items.length === 0) {
          toast.error(
            isJson
              ? 'No valid items found. Expected objects with an input field.'
              : 'No valid rows found. CSV must include an input column.',
          )
          return
        }
        await batchMutation.mutateAsync({ datasetId, items: items as any })
        toast.success(
          `Imported ${items.length} item${items.length === 1 ? '' : 's'}`,
        )
      } catch (err) {
        // A plan cap is shown inline with an Upgrade link, not as an error.
        if (isPlanLimitError(err)) return
        toast.error(
          `Failed to import file: ${err instanceof Error ? err.message : String(err)}`,
        )
      }
    }
    reader.readAsText(file)
  }

  const handleFiles = (files: FileList | null) => {
    const file = files?.[0]
    if (!file) return
    importFile(file)
  }

  const copySdkExample = async () => {
    await navigator.clipboard.writeText(selectedExample.code)
    toast.success(`Copied ${selectedExample.label} example`)
  }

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
  const { can } = usePermissions()
  const { permissions } = usePermissionSet([
    { permission: 'resource:edit', object: `dataset:${datasetId}` },
  ])
  const canEdit =
    can('resource:edit') ||
    permissions.has('resource:edit', `dataset:${datasetId}`)
  const [addItemOpen, setAddItemOpen] = useState(false)
  const navigate = useNavigate()
  const loadConversation = usePlaygroundStore((s) => s.loadConversation)

  const search = Route.useSearch()
  const setSearch = Route.useNavigate()
  const query = (search.search ?? '').trim().toLowerCase()
  const allItems = items ?? []
  // Search matches the item's input and expected output as text.
  const itemList = query
    ? allItems.filter((item: any) =>
        `${jsonText(item.input)} ${jsonText(item.expectedOutput)}`
          .toLowerCase()
          .includes(query),
      )
    : allItems

  const openInPlayground = (item: any) => {
    const input = item.input ?? {}
    const roles = new Set(['system', 'user', 'assistant'])
    const messages = Array.isArray(input.messages)
      ? input.messages
          .map((message: any) => ({
            role: (roles.has(message?.role)
              ? message.role
              : 'user') as PlaygroundRole,
            text:
              typeof message?.content === 'string'
                ? message.content
                : JSON.stringify(message?.content ?? ''),
          }))
          .filter((message: { text: string }) => message.text)
      : [
          {
            role: 'user' as PlaygroundRole,
            text: JSON.stringify(input, null, 2),
          },
        ]
    loadConversation({ messages })
    void navigate({ to: '/evaluations/playground' })
  }

  const deleteItem = (item: any) => {
    if (!confirm('Delete this dataset item?')) return
    deleteItemMutation.mutate(item.id)
  }

  const columns: ColumnConfig<any>[] = useMemo(
    () => [
      {
        id: 'case',
        header: 'Case',
        width: 90,
        minWidth: 70,
        render: (item: any) => {
          const index =
            allItems.findIndex((candidate: any) => candidate.id === item.id) + 1
          return (
            <span className="font-mono text-xs tabular-nums text-brand-main-400">
              #{index || '-'}
            </span>
          )
        },
      },
      {
        id: 'input',
        header: 'Input',
        width: 390,
        minWidth: 220,
        kind: 'json',
        copyValue: (item: any) => jsonText(item.input),
        render: (item: any) => (
          <span className="truncate font-mono text-xs text-brand-main-50">
            {jsonPreview(item.input)}
          </span>
        ),
      },
      {
        id: 'expectedOutput',
        header: 'Expected',
        width: 320,
        minWidth: 180,
        kind: 'json',
        copyValue: (item: any) => jsonText(item.expectedOutput),
        render: (item: any) =>
          hasJsonContent(item.expectedOutput) ? (
            <span className="truncate font-mono text-xs text-brand-main-200">
              {jsonPreview(item.expectedOutput)}
            </span>
          ) : (
            <span className="text-xs text-brand-main-400">-</span>
          ),
      },
      {
        id: 'source',
        header: 'Source',
        width: 100,
        minWidth: 80,
        render: (item: any) =>
          item.sourceTraceId ? (
            <span className={SOURCE_TAG}>trace</span>
          ) : (
            <span className={SOURCE_TAG}>manual</span>
          ),
      },
      {
        id: 'createdAt',
        header: 'Created',
        width: 170,
        minWidth: 140,
        render: (item: any) => (
          <span className="truncate text-xs text-brand-main-100">
            {item.createdAt ? formatTimestamp(item.createdAt) : '-'}
          </span>
        ),
      },
    ],
    [allItems],
  )

  const rowActions: RowAction<any>[] = [
    {
      label: 'Try in playground',
      icon: <Play className="h-4 w-4" />,
      onClick: openInPlayground,
    },
    ...(canEdit
      ? [
          {
            label: 'Delete',
            icon: <Trash2 className="h-4 w-4" />,
            variant: 'destructive' as const,
            onClick: deleteItem,
          },
        ]
      : []),
  ]

  // The item list loads one page; the dataset knows its real size.
  const count = Number(dataset?.itemCount ?? allItems.length)
  const partial = count > allItems.length
  /** The page's one row: back to Datasets, the dataset, item search and the two ways in. */
  const toolbar = (
    <PageToolbar>
      <div className="min-w-0 flex-1 basis-0">
        <DetailHeading
          backTo="/evaluations/datasets"
          backLabel="Datasets"
          title={dataset?.name ?? (datasetLoading ? '' : datasetId)}
          meta={items || dataset ? `${count} ${count === 1 ? 'item' : 'items'}` : undefined}
        />
      </div>
      {count > 0 && (
        <ToolbarSearch
          value={search.search ?? ''}
          onChange={(value) =>
            setSearch({
              search: (prev) => ({ ...prev, search: value || undefined }),
              replace: true,
            })
          }
          placeholder={partial ? `Search first ${allItems.length} items` : 'Search items'}
          label="Search items"
          className="max-md:order-last max-md:w-full max-md:basis-full"
        />
      )}
      {dataset && <ImportFromTracesButton />}
      {dataset && <AddItemButton />}
    </PageToolbar>
  )

  if (datasetLoading) {
    return (
      <div className="flex h-full w-full flex-col overflow-hidden">
        {toolbar}
        <SkelRows count={6} label="Loading dataset" lead="none" lines={1} meta trail="icon" flush className="es-rule-b" />
      </div>
    )
  }

  if (!dataset) {
    return (
      <div className="flex h-full w-full flex-col overflow-hidden">
        {toolbar}
        <ListEmpty icon="heroicons:circle-stack" title="Dataset not found">
          This dataset does not exist or has been deleted.
        </ListEmpty>
      </div>
    )
  }

  return (
    <div className="flex h-full w-full flex-col overflow-hidden">
      {toolbar}
      {itemsLoading ? (
        <SkelRows count={6} label="Loading items" lead="none" lines={1} meta trail="icon" flush className="es-rule-b" />
      ) : allItems.length === 0 && canEdit ? (
        <EmptyDatasetDropzone
          datasetId={datasetId}
          onAddItem={() => setAddItemOpen(true)}
        />
      ) : allItems.length === 0 ? (
        <ListEmpty icon="heroicons:inbox" title="No items yet">
          Items are added by hand, from a file, or from traces.
        </ListEmpty>
      ) : itemList.length === 0 ? (
        <ListEmpty
          icon="lucide:search"
          title="No items match"
          action={
            <Button
              variant="outline"
              onClick={() =>
                setSearch({
                  search: (prev) => ({ ...prev, search: undefined }),
                  replace: true,
                })
              }
            >
              Clear search
            </Button>
          }
        />
      ) : (
        <ResponsiveTable
          tableId="evaluations-dataset-items"
          columns={columns}
          data={itemList}
          enableResizing={true}
          minTableWidth="100%"
          rowKey={(item: any) => item.id}
          rowActions={rowActions}
          enableCellTooltips={true}
          emptyMessage="No items yet. Add items manually or import from traces."
        />
      )}

      {canEdit && (
        <AddItemSheet
          datasetId={datasetId}
          open={addItemOpen}
          onOpenChange={setAddItemOpen}
        />
      )}
    </div>
  )
}
