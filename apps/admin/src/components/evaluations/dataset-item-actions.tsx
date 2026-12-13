import { useState } from 'react'
import { useLocation } from '@tanstack/react-router'
import { Button } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { useCreateDatasetItemBatch } from '@/hooks/evaluations/use-datasets'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { usePermissions } from '@/hooks/auth'
import { usePermissionSet } from '@/hooks/authz/use-permission-set'
import { Icon } from '@iconify/react'
import { streamTraces, getTrace, getTraceByID } from '@/server/traces'
import { create } from '@everstack/client'
import { ListTracesRequestSchema } from '@everstack/proto/everstack/traces/v1/traces_service_pb'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { replayBlock } from '@/lib/replay-privacy'
import {
  formatDuration,
  formatCost,
  formatTokensCompact,
  truncateText,
  safeJsonParse,
  safeBigIntToNumber,
} from '@/utils/trace-formatters'
import { ProviderDisplay } from '@/components/providers/provider-icon'
import {
  evaluationErrorClass,
  evaluationInputClass,
  evaluationSheetBodyClass,
  evaluationSheetContentClass,
  evaluationSheetFooterClass,
  evaluationSheetSplitFooterClass,
} from '@/components/evaluations/evaluation-form'

const {
  Label,
  Input,
  Badge,
  Checkbox,
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetBody,
  SheetFooter,
} = ui

function useCanEditDataset(datasetId: string): boolean {
  const { can } = usePermissions()
  const { permissions } = usePermissionSet(
    datasetId
      ? [{ permission: 'resource:edit', object: `dataset:${datasetId}` }]
      : [],
  )
  return (
    can('resource:edit') ||
    permissions.has('resource:edit', `dataset:${datasetId}`)
  )
}

// ─── Import from traces ─────────────────────────────────────────────

function getInputPreview(traceInput: string): string {
  if (!traceInput) return 'No input'
  const messages = safeJsonParse<any[]>(traceInput, [])
  if (Array.isArray(messages) && messages.length > 0) {
    const firstMsg = messages[0]
    let content = firstMsg.content || ''
    if (typeof content === 'object' && content !== null) {
      if (Array.isArray(content)) {
        content = content
          .map(
            (block: any) =>
              block.text || block.content || JSON.stringify(block),
          )
          .join(' ')
      } else {
        content = content.text || content.content || JSON.stringify(content)
      }
    }
    return truncateText(String(content), 120)
  }
  return truncateText(traceInput, 120)
}

/** Pick traces to copy in as items. Renders a quiet row button and its sheet. */
export function ImportFromTracesButton() {
  const gate = useFeatureGate(FeatureKey.EVALUATIONS)
  const { pathname } = useLocation()
  const datasetId = pathname.split('/').filter(Boolean).pop() ?? ''
  const canEdit = useCanEditDataset(datasetId)
  const batchMutation = useCreateDatasetItemBatch()
  const [open, setOpen] = useState(false)
  const [preparing, setPreparing] = useState(false)
  const [problem, setProblem] = useState<string>()
  const busy = preparing || batchMutation.isPending
  const [traces, setTraces] = useState<Trace[]>([])
  const [selectedTraceIds, setSelectedTraceIds] = useState<Set<string>>(
    new Set(),
  )
  const [searchLoaded, setSearchLoaded] = useState(false)
  const [limit, setLimit] = useState('50')
  const [previewTrace, setPreviewTrace] = useState<Trace | null>(null)

  if (gate.isBlocked || !canEdit) return null

  const handleSearch = async () => {
    if (
      !Number.isInteger(Number(limit)) ||
      Number(limit) < 1 ||
      Number(limit) > 200
    ) {
      setProblem('Request between 1 and 200 traces.')
      return
    }
    setLoading(true)
    setProblem(undefined)
    setSearchLoaded(false)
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
      setProblem(err instanceof Error ? err.message : 'Could not load traces.')
    } finally {
      setLoading(false)
    }
  }

  const toggleTrace = (traceId: string) => {
    setSelectedTraceIds((prev) => {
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
      setSelectedTraceIds(new Set(traces.map((t) => t.traceId)))
    }
  }

  const handleImport = async () => {
    const selected = traces.filter((t) => selectedTraceIds.has(t.traceId))
    if (selected.length === 0) return

    if (busy) return
    setPreparing(true)
    setProblem(undefined)
    try {
      const prepare = async (t: Trace) => {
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
            const rootSpan = spans.find((s) => !s.parentSpanId) || spans[0]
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
          throw new Error(
            'A selected trace has no captured input. Deselect it and try again. No examples were added.',
          )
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
      }
      const items: Awaited<ReturnType<typeof prepare>>[] = []
      // Fetch missing trace bodies in bounded groups. Submit one atomic import.
      for (let i = 0; i < selected.length; i += 5)
        items.push(
          ...(await Promise.all(selected.slice(i, i + 5).map(prepare))),
        )
      await batchMutation.mutateAsync({ datasetId, items })
      resetAndClose()
    } catch (e) {
      setProblem(
        e instanceof Error
          ? e.message
          : 'Could not import the selected traces.',
      )
    } finally {
      setPreparing(false)
    }
  }

  const resetAndClose = () => {
    setOpen(false)
    setProblem(undefined)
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

  return (
    <>
      <button
        type="button"
        className={QUIET_BUTTON}
        aria-label="Import from traces"
        onClick={() => setOpen(true)}
      >
        <Icon icon="lucide:arrow-down-to-line" aria-hidden />
        <span className="max-md:hidden">Import from traces</span>
      </button>
      <Sheet open={open} onOpenChange={(v) => !v && !busy && resetAndClose()}>
        <SheetContent
          {...replayBlock}
          side="right"
          className={`${evaluationSheetContentClass} sm:max-w-2xl`}
        >
          <SheetHeader>
            <SheetTitle>Import from traces</SheetTitle>
          </SheetHeader>

          {problem && (
            <div className={`mx-6 mt-5 ${evaluationErrorClass}`}>{problem}</div>
          )}

          {/* Search controls */}
          <div className="flex items-center gap-2 border-b border-brand-main-700 px-6 py-4 flex-shrink-0">
            <div className="flex items-center gap-2 flex-1">
              <Label className="text-sm font-normal text-white light:text-brand-main-50 whitespace-nowrap">
                Limit
              </Label>
              <Input
                type="number"
                value={limit}
                onChange={(e: React.ChangeEvent<HTMLInputElement>) =>
                  setLimit(e.target.value)
                }
                className={`${evaluationInputClass} w-20`}
              />
            </div>
            <Button
              variant="default"
              onClick={handleSearch}
              disabled={loading || busy}
            >
              {loading ? (
                <>
                  <Icon
                    icon="lucide:loader-2"
                    className="mr-1.5 h-3.5 w-3.5 animate-spin"
                  />
                  Fetching...
                </>
              ) : (
                'Fetch traces'
              )}
            </Button>
          </div>

          {/* Traces list */}
          <div className="flex-1 min-h-0 overflow-y-auto scrollbar-macos">
            {!searchLoaded ? (
              <div className="flex flex-col items-center justify-center h-full gap-3 text-white/20 light:text-black/20">
                <Icon icon="lucide:search" className="h-10 w-10" />
                <p className="text-sm">Fetch traces to get started</p>
              </div>
            ) : traces.length === 0 ? (
              <div className="flex flex-col items-center justify-center h-full gap-3 text-white/20 light:text-black/20">
                <Icon icon="lucide:inbox" className="h-10 w-10" />
                <p className="text-sm">No traces found</p>
              </div>
            ) : (
              <div className="divide-y divide-brand-main-800">
                {/* Select all header */}
                <div className="flex items-center gap-3 px-6 py-2 bg-brand-main-950/80 sticky top-0 z-10">
                  <Checkbox
                    checked={
                      selectedTraceIds.size === traces.length &&
                      traces.length > 0
                    }
                    onCheckedChange={toggleAll}
                  />
                  <span className="text-xs text-white/50 light:text-black/50">
                    {selectedTraceIds.size > 0
                      ? `${selectedTraceIds.size} of ${traces.length} selected`
                      : `${traces.length} traces`}
                  </span>
                </div>

                {traces.map((trace) => (
                  <div
                    key={trace.traceId}
                    className={`flex items-start gap-3 px-6 py-3 cursor-pointer transition-colors ${
                      selectedTraceIds.has(trace.traceId)
                        ? 'bg-[var(--es-press)] shadow-[var(--es-selected-shadow)]'
                        : 'hover:bg-brand-main-900/70'
                    }`}
                    onClick={() => toggleTrace(trace.traceId)}
                  >
                    <div className="pt-0.5">
                      <Checkbox
                        checked={selectedTraceIds.has(trace.traceId)}
                        onClick={(e) => e.stopPropagation()}
                        onCheckedChange={() => toggleTrace(trace.traceId)}
                      />
                    </div>
                    <div className="flex-1 min-w-0 space-y-1.5">
                      {/* Row 1: ID + badges */}
                      <div className="flex items-center gap-2 flex-wrap">
                        <span className="font-mono text-xs text-white light:text-brand-main-50">
                          {trace.traceId.substring(0, 12)}...
                        </span>
                        <Badge
                          variant="secondary"
                          className={`text-[10px] px-1.5 py-0 ${
                            trace.status === 'success'
                              ? 'bg-success-surface-strong text-success'
                              : trace.status === 'error'
                                ? 'bg-danger-surface-strong text-danger'
                                : 'bg-warning-surface-strong text-warning'
                          }`}
                        >
                          {trace.status || 'unknown'}
                        </Badge>
                        {(trace.llmModel || trace.requestedModel) && (
                          <Badge
                            variant="secondary"
                            className="bg-brand-main-600 text-white/60 light:text-black/60 text-[10px] px-1.5 py-0"
                          >
                            {trace.llmModel || trace.requestedModel}
                          </Badge>
                        )}
                        {trace.provider && (
                          <span className="text-[10px] text-white/30 light:text-black/30">
                            <ProviderDisplay
                              providerName={trace.provider}
                              isActive={false}
                              useImage={false}
                            />
                          </span>
                        )}
                      </div>

                      {/* Row 2: Input preview */}
                      <p className="text-xs text-white/50 light:text-black/50 leading-relaxed line-clamp-2">
                        {getInputPreview(trace.traceInput)}
                      </p>

                      {/* Row 3: Stats */}
                      <div className="flex items-center gap-3 text-[10px] text-white/30 light:text-black/30">
                        <span>{formatDuration(trace.totalDuration)}</span>
                        <span className="text-white/10 light:text-black/10">
                          |
                        </span>
                        <span>{formatCost(trace.totalCost)}</span>
                        <span className="text-white/10 light:text-black/10">
                          |
                        </span>
                        <span>
                          {formatTokensCompact(
                            totalTokens(trace) > 0 ? totalTokens(trace) : null,
                          )}{' '}
                          tokens
                        </span>
                        <span className="text-white/10 light:text-black/10">
                          |
                        </span>
                        <span>{trace.spanCount} spans</span>
                      </div>
                    </div>

                    {/* Preview button */}
                    <button
                      onClick={(e) => {
                        e.stopPropagation()
                        setPreviewTrace(trace)
                      }}
                      className="text-white/20 light:text-black/20 hover:text-white/60 light:hover:text-black/60 transition-colors p-1 mt-0.5"
                      title="Preview trace"
                    >
                      <Icon icon="lucide:eye" className="h-3.5 w-3.5" />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>

          {/* Footer */}
          <SheetFooter className={evaluationSheetSplitFooterClass}>
            <Button variant="outline" onClick={resetAndClose}>
              Cancel
            </Button>
            <Button
              variant="default"
              onClick={handleImport}
              disabled={selectedTraceIds.size === 0 || busy}
            >
              {busy
                ? 'Importing...'
                : `Import ${selectedTraceIds.size} Trace${selectedTraceIds.size !== 1 ? 's' : ''}`}
            </Button>
          </SheetFooter>
        </SheetContent>
      </Sheet>

      {/* Trace preview sheet */}
      {previewTrace && (
        <Sheet open={!!previewTrace} onOpenChange={() => setPreviewTrace(null)}>
          <SheetContent
            {...replayBlock}
            side="right"
            className={`${evaluationSheetContentClass} sm:max-w-[640px]`}
          >
            <SheetHeader>
              <SheetTitle className="text-white light:text-brand-main-50 text-sm font-mono">
                Trace {previewTrace.traceId.substring(0, 16)}...
              </SheetTitle>
            </SheetHeader>

            <SheetBody className={evaluationSheetBodyClass}>
              <div className="space-y-4">
                {/* Trace metadata */}
                <div className="grid grid-cols-2 gap-3">
                  <div className="space-y-1">
                    <span className="text-[10px] text-white/30 light:text-black/30 uppercase tracking-wide">
                      Model
                    </span>
                    <p className="text-xs text-white light:text-brand-main-50">
                      {previewTrace.llmModel ||
                        previewTrace.requestedModel ||
                        '-'}
                    </p>
                  </div>
                  <div className="space-y-1">
                    <span className="text-[10px] text-white/30 light:text-black/30 uppercase tracking-wide">
                      Provider
                    </span>
                    <p className="text-xs text-white light:text-brand-main-50">
                      {previewTrace.provider || '-'}
                    </p>
                  </div>
                  <div className="space-y-1">
                    <span className="text-[10px] text-white/30 light:text-black/30 uppercase tracking-wide">
                      Duration
                    </span>
                    <p className="text-xs text-white light:text-brand-main-50">
                      {formatDuration(previewTrace.totalDuration)}
                    </p>
                  </div>
                  <div className="space-y-1">
                    <span className="text-[10px] text-white/30 light:text-black/30 uppercase tracking-wide">
                      Cost
                    </span>
                    <p className="text-xs text-white light:text-brand-main-50">
                      {formatCost(previewTrace.totalCost)}
                    </p>
                  </div>
                  <div className="space-y-1">
                    <span className="text-[10px] text-white/30 light:text-black/30 uppercase tracking-wide">
                      Tokens
                    </span>
                    <p className="text-xs text-white light:text-brand-main-50">
                      {previewTrace.tokenBreakdown
                        ? `${safeBigIntToNumber(previewTrace.tokenBreakdown.inputTokens).toLocaleString()} in / ${safeBigIntToNumber(previewTrace.tokenBreakdown.outputTokens).toLocaleString()} out`
                        : '-'}
                    </p>
                  </div>
                  <div className="space-y-1">
                    <span className="text-[10px] text-white/30 light:text-black/30 uppercase tracking-wide">
                      Status
                    </span>
                    <Badge
                      variant="secondary"
                      className={`text-[10px] ${
                        previewTrace.status === 'success'
                          ? 'bg-success-surface-strong text-success'
                          : previewTrace.status === 'error'
                            ? 'bg-danger-surface-strong text-danger'
                            : 'bg-warning-surface-strong text-warning'
                      }`}
                    >
                      {previewTrace.status || 'unknown'}
                    </Badge>
                  </div>
                </div>

                {/* Input */}
                <div className="space-y-1.5">
                  <span className="text-[10px] text-white/30 light:text-black/30 uppercase tracking-wide">
                    Input (will be used as dataset input)
                  </span>
                  <pre className="text-xs text-white/70 light:text-black/70 bg-brand-main-800/50 border border-brand-main-600 rounded-md p-3 overflow-x-auto max-h-48 whitespace-pre-wrap">
                    {previewTrace.traceInput
                      ? (() => {
                          try {
                            return JSON.stringify(
                              JSON.parse(previewTrace.traceInput),
                              null,
                              2,
                            )
                          } catch {
                            return previewTrace.traceInput
                          }
                        })()
                      : 'No input'}
                  </pre>
                </div>

                {/* Output */}
                <div className="space-y-1.5">
                  <span className="text-[10px] text-white/30 light:text-black/30 uppercase tracking-wide">
                    Output (will be used as expected output)
                  </span>
                  <pre className="text-xs text-white/70 light:text-black/70 bg-brand-main-800/50 border border-brand-main-600 rounded-md p-3 overflow-x-auto max-h-48 whitespace-pre-wrap">
                    {previewTrace.traceOutput
                      ? (() => {
                          try {
                            return JSON.stringify(
                              JSON.parse(previewTrace.traceOutput),
                              null,
                              2,
                            )
                          } catch {
                            return previewTrace.traceOutput
                          }
                        })()
                      : 'No output'}
                  </pre>
                </div>
              </div>
            </SheetBody>
            <SheetFooter className={evaluationSheetFooterClass}>
              <Button variant="outline" onClick={() => setPreviewTrace(null)}>
                Close
              </Button>
            </SheetFooter>
          </SheetContent>
        </Sheet>
      )}
    </>
  )
}
