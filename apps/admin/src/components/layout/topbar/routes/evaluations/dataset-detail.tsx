import { useState, useCallback, useRef } from 'react'
import { Link, useLocation } from '@tanstack/react-router'
import { Button } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { type ActionGroup } from '@/components/layout/topbar/types'
import { useDataset, useCreateDatasetItem, useCreateDatasetItemBatch } from '@/hooks/evaluations/use-datasets'
import { Icon } from '@iconify/react'
import { streamTraces, getTrace, getTraceByID } from '@/server/traces'
import { create } from '@everstack/client'
import { ListTracesRequestSchema } from '@everstack/proto/everstack/traces/v1/traces_service_pb'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import {
    formatDuration,
    formatCost,
    formatTokensCompact,
    truncateText,
    safeJsonParse,
    safeBigIntToNumber,
} from '@/utils/trace-formatters'
import { ProviderDisplay } from '@/components/providers/provider-icon'

const {
    Label,
    Textarea,
    Input,
    Badge,
    Checkbox,
    Sheet,
    SheetContent,
    SheetHeader,
    SheetTitle,
    SheetDescription,
    SheetBody,
} = ui

function DatasetBreadcrumb() {
    const { pathname } = useLocation()
    const segments = pathname.split('/').filter(Boolean)
    const datasetId = segments.length > 1 ? segments[segments.length - 1] : ''

    const { data: dataset, isLoading } = useDataset(datasetId)

    return (
        <div className="flex items-center gap-1.5">
            <Link to="/evaluations/datasets" className="text-sm font-normal text-brand-main-300 hover:text-white/80 transition-colors">
                Datasets
            </Link>
            {datasetId && (
                <>
                    <span className="text-brand-main-400 text-sm">/</span>
                    {isLoading ? (
                        <span className="inline-block h-4 w-24 rounded bg-white/10 animate-pulse" />
                    ) : (
                        <span className="text-sm text-white font-normal">
                            {dataset?.name ?? datasetId}
                        </span>
                    )}
                </>
            )}
        </div>
    )
}

// ─── Add Item Button ────────────────────────────────────────────────

function AddItemButton() {
    const { pathname } = useLocation()
    const datasetId = pathname.split('/').filter(Boolean).pop() ?? ''
    const createItemMutation = useCreateDatasetItem()
    const batchMutation = useCreateDatasetItemBatch()
    const [open, setOpen] = useState(false)
    const [inputJson, setInputJson] = useState('{}')
    const [expectedOutputJson, setExpectedOutputJson] = useState('{}')
    const [isDragging, setIsDragging] = useState(false)
    const [fileItems, setFileItems] = useState<Array<{ input: any; expectedOutput?: any }>>([])
    const [fileError, setFileError] = useState<string | null>(null)
    const fileInputRef = useRef<HTMLInputElement>(null)

    const handleSubmitManual = async (e: React.FormEvent) => {
        e.preventDefault()
        setFileError(null)
        try {
            const input = JSON.parse(inputJson)
            const expectedOutput = expectedOutputJson.trim() ? JSON.parse(expectedOutputJson) : undefined
            await createItemMutation.mutateAsync({ datasetId, input, expectedOutput })
            resetAndClose()
        } catch (err) {
            if (err instanceof SyntaxError) {
                setFileError('Invalid JSON in input or expected output')
            }
        }
    }

    const handleSubmitBatch = async () => {
        if (fileItems.length === 0) return
        await batchMutation.mutateAsync({ datasetId, items: fileItems })
        resetAndClose()
    }

    const parseFile = useCallback((file: File) => {
        setFileError(null)
        const reader = new FileReader()
        reader.onload = (e) => {
            try {
                const text = e.target?.result as string
                const parsed = JSON.parse(text)
                const items = Array.isArray(parsed) ? parsed : [parsed]
                const validated = items.map((item: any) => {
                    if (!item.input || typeof item.input !== 'object') {
                        throw new Error('Each item must have an "input" object field')
                    }
                    return {
                        input: item.input,
                        expectedOutput: item.expectedOutput ?? item.expected_output,
                        metadata: item.metadata,
                    }
                })
                setFileItems(validated)
            } catch (err) {
                setFileError(err instanceof Error ? err.message : 'Failed to parse JSON file')
                setFileItems([])
            }
        }
        reader.readAsText(file)
    }, [])

    const handleDrop = useCallback((e: React.DragEvent) => {
        e.preventDefault()
        setIsDragging(false)
        const file = e.dataTransfer.files[0]
        if (file && (file.type === 'application/json' || file.name.endsWith('.json') || file.name.endsWith('.jsonl'))) {
            parseFile(file)
        } else {
            setFileError('Please drop a .json or .jsonl file')
        }
    }, [parseFile])

    const resetAndClose = () => {
        setOpen(false)
        setInputJson('{}')
        setExpectedOutputJson('{}')
        setFileItems([])
        setFileError(null)
    }

    const error = createItemMutation.error || batchMutation.error

    return (
        <>
            <Button variant="default" onClick={() => setOpen(true)}>
                Add Item
            </Button>
            <Sheet open={open} onOpenChange={(v) => !v && resetAndClose()}>
                <SheetContent side="right" className="min-w-[28rem]">
                    <SheetHeader>
                        <SheetTitle className="text-white">Add Dataset Items</SheetTitle>
                        <SheetDescription className="text-white/60 mt-1 text-xs">
                            Add items manually or drag & drop a JSON file
                        </SheetDescription>
                    </SheetHeader>

                    <SheetBody>
                    {(error || fileError) && (
                        <div className="rounded-lg border border-red-500/20 bg-red-500/10 p-3 text-sm text-red-400">
                            {fileError ?? (error as Error)?.message}
                        </div>
                    )}

                    {/* Drag & drop zone */}
                    <div
                        onDragOver={(e) => { e.preventDefault(); setIsDragging(true) }}
                        onDragLeave={(e) => { e.preventDefault(); setIsDragging(false) }}
                        onDrop={handleDrop}
                        onClick={() => fileInputRef.current?.click()}
                        className={`border-2 border-dashed rounded-lg p-6 text-center cursor-pointer transition-colors ${isDragging
                            ? 'border-brand-secondary-500 bg-brand-secondary-500/10'
                            : fileItems.length > 0
                                ? 'border-emerald-500/50 bg-emerald-500/5'
                                : 'border-brand-main-500 hover:border-brand-main-400 bg-brand-main-800/30'
                            }`}
                    >
                        <input
                            ref={fileInputRef}
                            type="file"
                            accept=".json,.jsonl"
                            className="hidden"
                            onChange={(e) => { const f = e.target.files?.[0]; if (f) parseFile(f) }}
                        />
                        {fileItems.length > 0 ? (
                            <div className="space-y-1">
                                <Icon icon="lucide:check-circle" className="h-8 w-8 mx-auto text-emerald-400" />
                                <p className="text-sm text-emerald-400 font-medium">{fileItems.length} items parsed</p>
                                <p className="text-xs text-white/30">Click or drop another file to replace</p>
                            </div>
                        ) : (
                            <div className="space-y-1">
                                <Icon icon="lucide:upload" className="h-8 w-8 mx-auto text-white/30" />
                                <p className="text-sm text-white/60">Drop a JSON file here or click to browse</p>
                                <p className="text-xs text-white/30">Array of objects with "input" and optional "expectedOutput"</p>
                            </div>
                        )}
                    </div>

                    {fileItems.length > 0 ? (
                        <div className="flex justify-end gap-3 mt-6 border-t border-brand-main-700/60 pt-4">
                            <Button type="button" variant="outline" onClick={resetAndClose}>Cancel</Button>
                            <Button variant="default" onClick={handleSubmitBatch} disabled={batchMutation.isPending}>
                                {batchMutation.isPending ? 'Importing...' : `Import ${fileItems.length} Items`}
                            </Button>
                        </div>
                    ) : (
                        <>
                            <div className="flex items-center gap-3">
                                <div className="h-px flex-1 bg-brand-main-600" />
                                <span className="text-xs text-white/30 uppercase tracking-wide">or add manually</span>
                                <div className="h-px flex-1 bg-brand-main-600" />
                            </div>

                            <form onSubmit={handleSubmitManual} className="space-y-4">
                                <div className="space-y-2">
                                    <Label className="text-white/60 text-xs">Input (JSON)</Label>
                                    <Textarea
                                        value={inputJson}
                                        onChange={(e: React.ChangeEvent<HTMLTextAreaElement>) => setInputJson(e.target.value)}
                                        rows={4}
                                        className="font-mono text-sm"
                                        placeholder='{"messages": [{"role": "user", "content": "Hello"}]}'
                                    />
                                </div>
                                <div className="space-y-2">
                                    <Label className="text-white/60 text-xs">Expected Output (JSON, optional)</Label>
                                    <Textarea
                                        value={expectedOutputJson}
                                        onChange={(e: React.ChangeEvent<HTMLTextAreaElement>) => setExpectedOutputJson(e.target.value)}
                                        rows={4}
                                        className="font-mono text-sm"
                                        placeholder='{"content": "Hi there! How can I help you?"}'
                                    />
                                </div>
                                <div className="flex justify-end gap-3 mt-6 border-t border-brand-main-700/60 pt-4">
                                    <Button type="button" variant="outline" onClick={resetAndClose}>Cancel</Button>
                                    <Button type="submit" variant="default" disabled={createItemMutation.isPending}>
                                        {createItemMutation.isPending ? 'Adding...' : 'Add Item'}
                                    </Button>
                                </div>
                            </form>
                        </>
                    )}
                    </SheetBody>
                </SheetContent>
            </Sheet>
        </>
    )
}

// ─── Import from Traces ─────────────────────────────────────────────

function getInputPreview(traceInput: string): string {
    if (!traceInput) return 'No input'
    const messages = safeJsonParse<any[]>(traceInput, [])
    if (Array.isArray(messages) && messages.length > 0) {
        const firstMsg = messages[0]
        let content = firstMsg.content || ''
        if (typeof content === 'object' && content !== null) {
            if (Array.isArray(content)) {
                content = content.map((block: any) => block.text || block.content || JSON.stringify(block)).join(' ')
            } else {
                content = content.text || content.content || JSON.stringify(content)
            }
        }
        return truncateText(String(content), 120)
    }
    return truncateText(traceInput, 120)
}

function getOutputPreview(traceOutput: string): string {
    if (!traceOutput) return ''
    const parsed = safeJsonParse<any>(traceOutput, null)
    if (parsed) {
        if (typeof parsed === 'string') return truncateText(parsed, 80)
        if (parsed.content) return truncateText(String(parsed.content), 80)
        if (parsed.text) return truncateText(String(parsed.text), 80)
    }
    return truncateText(traceOutput, 80)
}

function ImportFromTracesButton() {
    const { pathname } = useLocation()
    const datasetId = pathname.split('/').filter(Boolean).pop() ?? ''
    const batchMutation = useCreateDatasetItemBatch()
    const [open, setOpen] = useState(false)
    const [traces, setTraces] = useState<Trace[]>([])
    const [selectedTraceIds, setSelectedTraceIds] = useState<Set<string>>(new Set())
    const [searchLoaded, setSearchLoaded] = useState(false)
    const [limit, setLimit] = useState('50')
    const [previewTrace, setPreviewTrace] = useState<Trace | null>(null)

    const handleSearch = async () => {
        setLoading(true)
        setTraces([])
        setSelectedTraceIds(new Set())
        setPreviewTrace(null)
        try {
            const request = create(ListTracesRequestSchema, {
                limit: parseInt(limit) || 50,
                tenantId: '',
                model: '',
                provider: '',
                statusCode: '',
                correlationId: '',
                userId: '',
                sessionId: '',
                environment: '',
            })
            const collected: Trace[] = []
            for await (const trace of streamTraces(request)) {
                collected.push(trace)
                if (collected.length >= (parseInt(limit) || 50)) break
            }
            setTraces(collected)
            setSearchLoaded(true)
        } catch (err) {
            console.error('Failed to fetch traces:', err)
        } finally {
            setLoading(false)
        }
    }

    const toggleTrace = (traceId: string) => {
        setSelectedTraceIds(prev => {
            const next = new Set(prev)
            if (next.has(traceId)) next.delete(traceId)
            else next.add(traceId)
            return next
        })
    }

    const toggleAll = () => {
        if (selectedTraceIds.size === traces.length) {
            setSelectedTraceIds(new Set())
        } else {
            setSelectedTraceIds(new Set(traces.map(t => t.traceId)))
        }
    }

    const handleImport = async () => {
        const selected = traces.filter(t => selectedTraceIds.has(t.traceId))
        if (selected.length === 0) return

        const items = await Promise.all(
            selected.map(async (t) => {
                let traceInput = t.traceInput
                let traceOutput = t.traceOutput
                let model = t.llmModel || t.requestedModel || ''

                // If traceInput/traceOutput are empty, fetch full trace + spans
                if (!traceInput || !traceOutput) {
                    const [full, spans] = await Promise.all([
                        getTrace(t.traceId).catch(() => null),
                        getTraceByID(t.traceId).catch(() => []),
                    ])
                    if (full) {
                        traceInput = traceInput || full.traceInput
                        traceOutput = traceOutput || full.traceOutput
                        if (!model) model = full.llmModel || full.requestedModel || ''
                    }
                    // Extract from root span attributes if still missing
                    if ((!traceInput || !traceOutput) && spans.length > 0) {
                        const rootSpan = spans.find(s => !s.parentSpanId) || spans[0]
                        const attrs = rootSpan.spanAttributes ?? {}
                        if (!traceInput && attrs['trace.input']) {
                            traceInput = attrs['trace.input']
                        }
                        if (!traceOutput && attrs['trace.output']) {
                            traceOutput = attrs['trace.output']
                        }
                        // Try gen_ai / llm attributes as fallback
                        if (!traceInput && attrs['gen_ai.request.messages']) {
                            traceInput = attrs['gen_ai.request.messages']
                        }
                        if (!traceOutput && attrs['gen_ai.response.text']) {
                            traceOutput = attrs['gen_ai.response.text']
                        }
                        if (!model && attrs['llm.request.model']) {
                            model = attrs['llm.request.model']
                        }
                        if (!model && attrs['model.requested']) {
                            model = attrs['model.requested']
                        }
                    }
                }

                // Parse and normalize input into an object with expected keys
                let inputObj: Record<string, any>
                if (traceInput) {
                    const parsed = safeJsonParse(traceInput, { raw: traceInput })
                    if (Array.isArray(parsed)) {
                        inputObj = { messages: parsed }
                    } else if (typeof parsed === 'string') {
                        inputObj = { content: parsed }
                    } else if (typeof parsed === 'object' && parsed !== null) {
                        inputObj = parsed as Record<string, any>
                    } else {
                        inputObj = { content: String(parsed) }
                    }
                } else {
                    inputObj = { traceId: t.traceId }
                }

                // Parse and normalize output
                let outputObj: Record<string, any> | undefined
                if (traceOutput) {
                    const parsed = safeJsonParse(traceOutput, { raw: traceOutput })
                    if (Array.isArray(parsed)) {
                        outputObj = { messages: parsed }
                    } else if (typeof parsed === 'string') {
                        outputObj = { content: parsed }
                    } else if (typeof parsed === 'object' && parsed !== null) {
                        outputObj = parsed as Record<string, any>
                    } else {
                        outputObj = { content: String(parsed) }
                    }
                }

                return {
                    input: inputObj as any,
                    expectedOutput: outputObj as any,
                    sourceTraceId: t.traceId,
                    metadata: {
                        model,
                        provider: t.provider || '',
                        totalCost: String(t.totalCost ?? 0),
                    },
                }
            })
        )

        await batchMutation.mutateAsync({ datasetId, items })
        resetAndClose()
    }

    const resetAndClose = () => {
        setOpen(false)
        setTraces([])
        setSelectedTraceIds(new Set())
        setSearchLoaded(false)
        setLoading(false)
        setPreviewTrace(null)
    }

    const totalTokens = (t: Trace) => {
        if (!t.tokenBreakdown) return 0
        return safeBigIntToNumber(t.tokenBreakdown.totalTokens)
    }

}

export const EvaluationsDatasetsDetailActions: ActionGroup[] = [
    {
        title: <DatasetBreadcrumb />,
    },
    {
        actions: [
            {
                type: 'custom',
                key: 'import-traces',
                label: 'Import from Traces',
                component: ImportFromTracesButton,
            },
            {
                type: 'custom',
                key: 'add-item',
                label: 'Add Item',
                component: AddItemButton,
            },
        ],
    },
]
