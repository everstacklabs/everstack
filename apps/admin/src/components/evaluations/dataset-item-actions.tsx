import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import {
  ArrowDownToLine,
  ArrowUpRight,
  ChevronDown,
  Search,
} from 'lucide-react'
import { RelativeTime } from '@everstack/admin-core'
import { create, timestampFromDate } from '@everstack/client'
import { ListTracesRequestSchema } from '@everstack/proto/everstack/traces/v1/traces_service_pb'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { ui } from '@everstack/ui'
import { Button, Input, toast } from '@everstack/ui/components'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { useCreateDatasetItemBatch } from '@/hooks/evaluations/use-datasets'
import { useOrganizationId } from '@/hooks/evaluations/use-evaluation-org'
import { replayBlock } from '@/lib/replay-privacy'
import { getTrace, getTraceByID, streamTraces } from '@/server/traces'
import {
  formatCost,
  formatDuration,
  formatTokensCompact,
  safeBigIntToNumber,
} from '@/utils/trace-formatters'
import { Check, fieldClass, fieldHint, Picker } from './definition-fields'
import {
  evaluationErrorClass,
  evaluationSheetContentClass,
  evaluationSheetSplitFooterClass,
} from './evaluation-form'
import type { Example } from './examples'
import { InputDetails } from './input-details'
import { inputPreview, readable } from './results'
import {
  completeCapture,
  exampleFromTrace,
  question,
  traceInput,
  traceReference,
} from './trace-example'

const { Sheet, SheetContent, SheetHeader, SheetTitle, SheetBody, SheetFooter } =
  ui
const ranges = [
  { id: '1', label: 'Last hour' },
  { id: '24', label: 'Last 24 hours' },
  { id: '168', label: 'Last 7 days' },
  { id: '720', label: 'Last 30 days' },
]
const defaults = { hours: '24', text: '', session: '', limit: '50' }

// Only traces with a recorded input can become examples, so the list hides
// the rest (health checks, tool-only spans) instead of letting them be
// selected and fail the import. A trace whose list summary has no body is
// resolved first, since legacy captures keep the input elsewhere.
async function findTraces(
  filters: typeof defaults,
  until: number,
  signal: AbortSignal,
) {
  const limit = Number(filters.limit)
  const request = create(ListTracesRequestSchema, {
    from: timestampFromDate(new Date(until - Number(filters.hours) * 3600000)),
    to: timestampFromDate(new Date(until)),
    query: filters.text.trim() || undefined,
    sessionId: filters.session.trim() || undefined,
    // Ask for extra so hidden traces do not leave the list short.
    limit: Math.min(limit * 3, 1000),
  })
  const traces = new Map<string, Trace>()
  let hidden = 0
  let pending: Trace[] = []
  const settle = async () => {
    const resolved = await Promise.all(
      pending.map((t) => resolveTrace(t, false, signal).catch(() => t)),
    )
    pending = []
    for (const t of resolved) {
      if (traces.size >= limit) break
      if (traceInput(t.traceInput)) traces.set(t.traceId, { ...t } as Trace)
      else hidden++
    }
  }
  for await (const trace of streamTraces(request, { signal })) {
    if (!trace.traceId || traces.has(trace.traceId)) continue
    if (traceInput(trace.traceInput)) traces.set(trace.traceId, trace)
    else pending.push(trace)
    if (pending.length >= 5) await settle()
    if (traces.size >= limit) break
  }
  if (traces.size < limit && pending.length) await settle()
  return { traces: [...traces.values()], hidden }
}

async function resolveTrace(
  t: Trace,
  needAnswer: boolean,
  signal?: AbortSignal,
) {
  if (t.traceInput && (!needAnswer || t.traceOutput)) return t
  const full = await getTrace(t.traceId, { signal }).catch(() => null)
  signal?.throwIfAborted()
  const merged = completeCapture(t, full)
  if (merged.traceInput && (!needAnswer || merged.traceOutput)) return merged
  const spans = await getTraceByID(t.traceId, { signal })
  return completeCapture(
    merged,
    null,
    spans.find((s) => !s.parentSpanId)?.spanAttributes,
  )
}

function TracePreview({ trace }: { trace: Trace }) {
  const org = useOrganizationId()
  const { data, isPending, error } = useQuery({
    queryKey: ['dataset-trace-preview', org, trace.traceId],
    queryFn: ({ signal }) => resolveTrace(trace, true, signal),
    gcTime: 0,
    retry: false,
    staleTime: Infinity,
  })
  const input = traceInput(data?.traceInput ?? '')
  const answer = traceReference(data?.traceOutput ?? '')
  return (
    <div className="space-y-2 pb-3 pl-6 pr-3 text-[13px] leading-5 text-brand-main-100 [overflow-wrap:anywhere]">
      {isPending ? (
        <p className={fieldHint}>Loading conversation…</p>
      ) : error ? (
        <p role="alert" className={evaluationErrorClass}>
          {error.message}
        </p>
      ) : (
        <>
          <div>
            <h4 className={fieldHint}>Input</h4>
            <p className="whitespace-pre-wrap">
              {inputPreview(input) || 'No input recorded'}
            </p>
            <InputDetails value={input} expanded />
          </div>
          <div>
            <h4 className={fieldHint}>Captured answer</h4>
            <p className="whitespace-pre-wrap">
              {readable(answer) || 'No answer recorded'}
            </p>
          </div>
        </>
      )}
      <Link
        className="inline-flex items-center gap-1 underline underline-offset-2"
        to="/observability/traces"
        search={{ trace: trace.traceId }}
        target="_blank"
        rel="noopener noreferrer"
      >
        Open trace <ArrowUpRight className="size-3.5" />
      </Link>
    </div>
  )
}

export function ImportFromTracesButton({ datasetId }: { datasetId: string }) {
  const gate = useFeatureGate(FeatureKey.EVALUATIONS)
  const org = useOrganizationId()
  const [open, setOpen] = useState(false)
  if (gate.isBlocked) return null
  return (
    <>
      <button
        type="button"
        className={QUIET_BUTTON}
        aria-label="Import from traces"
        onClick={() => setOpen(true)}
      >
        <ArrowDownToLine aria-hidden />
        <span className="max-md:hidden">Import from traces</span>
      </button>
      {open && (
        <TraceImporter
          key={org}
          org={org}
          datasetId={datasetId}
          close={() => setOpen(false)}
        />
      )}
    </>
  )
}

function TraceImporter({
  datasetId,
  org,
  close,
}: {
  datasetId: string
  org: string
  close: () => void
}) {
  const [filters, setFilters] = useState(defaults)
  const [until, setUntil] = useState<number | undefined>(Date.now)
  const [expanded, setExpanded] = useState<string>()
  const [selection, setSelection] = useState(new Set<string>())
  const [includeAnswer, setIncludeAnswer] = useState(false)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<string>()
  const batch = useCreateDatasetItemBatch()
  const list = useQuery({
    queryKey: ['dataset-traces', org, datasetId, until],
    queryFn: ({ signal }) => findTraces(filters, until!, signal),
    enabled: until !== undefined,
    retry: false,
    staleTime: Infinity,
    gcTime: 0,
  })
  const traces = list.data?.traces ?? []
  const hidden = list.data?.hidden ?? 0
  const selected = traces.filter((t) => selection.has(t.traceId))
  const change = (patch: Partial<typeof filters>) => {
    setFilters({ ...filters, ...patch })
    setUntil(undefined)
    setSelection(new Set())
    setExpanded(undefined)
    setProblem(undefined)
  }
  const save = async () => {
    if (!selected.length || busy || !until) return
    setBusy(true)
    setProblem(undefined)
    try {
      const items: Example[] = []
      // Bound any legacy trace lookups and issue a single atomic write.
      for (let i = 0; i < selected.length; i += 5)
        items.push(
          ...(await Promise.all(
            selected
              .slice(i, i + 5)
              .map(async (trace) =>
                exampleFromTrace(
                  await resolveTrace(trace, includeAnswer),
                  includeAnswer,
                ),
              ),
          )),
        )
      await batch.mutateAsync({ datasetId, items })
      const references = items.filter((x) => x.expectedOutput).length
      toast.success(
        `Imported ${items.length} ${items.length === 1 ? 'example' : 'examples'}${includeAnswer ? ` with ${references} ${references === 1 ? 'reference' : 'references'}` : ''}.`,
      )
      close()
    } catch (error) {
      setProblem(
        error instanceof Error
          ? error.message
          : 'Could not import the selected traces.',
      )
    } finally {
      setBusy(false)
    }
  }
  return (
    <Sheet
      open
      onOpenChange={(v) => {
        if (!v && !busy) close()
      }}
    >
      <SheetContent
        {...replayBlock}
        side="right"
        className={`${evaluationSheetContentClass} sm:max-w-2xl`}
      >
        <SheetHeader>
          <SheetTitle>Import from traces</SheetTitle>
          <ui.SheetDescription className="sr-only">
            Search traces, preview the conversation and select inputs to add to
            the dataset.
          </ui.SheetDescription>
        </SheetHeader>
        <form
          className="space-y-2 border-b border-[var(--es-edge)] px-4 py-3 sm:px-6"
          onSubmit={(e) => {
            e.preventDefault()
            if (busy || list.isFetching) return
            setSelection(new Set())
            setExpanded(undefined)
            setProblem(undefined)
            setUntil(Date.now())
          }}
        >
          <div className="grid gap-2 sm:grid-cols-[1.5fr_1fr]">
            <Input
              type="search"
              className={fieldClass}
              placeholder="Search questions and answers"
              aria-label="Search questions and answers"
              disabled={busy}
              value={filters.text}
              onChange={(e) => change({ text: e.target.value })}
            />
            <Input
              className={fieldClass}
              placeholder="Session ID"
              aria-label="Session ID"
              disabled={busy}
              value={filters.session}
              onChange={(e) => change({ session: e.target.value })}
            />
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Picker
              options={ranges}
              value={filters.hours}
              onChange={(hours) => change({ hours })}
              disabled={busy}
              placeholder="Time range"
            />
            <label className="inline-flex items-center gap-2 text-xs text-brand-main-300">
              Limit
              <Input
                className={`${fieldClass} w-[4.25rem]`}
                type="number"
                min={1}
                max={200}
                step={1}
                required
                value={filters.limit}
                disabled={busy}
                onChange={(e) => change({ limit: e.target.value })}
              />
            </label>
            <Button
              type="submit"
              size="sm"
              variant="outline"
              className="ml-auto"
              disabled={busy || list.isFetching}
            >
              {list.isFetching ? 'Searching…' : 'Find traces'}
            </Button>
          </div>
        </form>
        {problem && (
          <p
            role="alert"
            className={`mx-4 mt-2 sm:mx-6 ${evaluationErrorClass}`}
          >
            {problem}
          </p>
        )}
        <SheetBody className="min-h-0 flex-1 overflow-y-auto px-4 py-0 scrollbar-macos sm:px-6">
          {!until ? (
            <ListEmpty
              icon={Search}
              title="Find traces to see matching conversations"
            />
          ) : list.isPending ? (
            <p role="status" className="py-6 text-[13px] text-brand-main-300">
              Loading traces…
            </p>
          ) : list.error ? (
            <p role="alert" className={evaluationErrorClass}>
              {list.error.message}
            </p>
          ) : !traces.length ? (
            <ListEmpty
              icon={Search}
              title={hidden ? 'No traces with an input' : 'No traces found'}
            >
              {hidden
                ? `${hidden} matching ${hidden === 1 ? 'trace has' : 'traces have'} no recorded input. Try a longer time range or remove a filter.`
                : 'Try a longer time range or remove a filter.'}
            </ListEmpty>
          ) : (
            <>
              <div className="flex items-center justify-between border-b border-[var(--es-edge)] py-2">
                <Check
                  checked={selected.length === traces.length}
                  onChange={(all) =>
                    setSelection(
                      new Set(all ? traces.map((t) => t.traceId) : []),
                    )
                  }
                  disabled={busy}
                >
                  Select all
                </Check>
                <span className={fieldHint} aria-live="polite">
                  {selected.length} of {traces.length} selected
                  {hidden > 0 && ` · ${hidden} without an input hidden`}
                </span>
              </div>
              {traces.map((trace, index) => {
                const id = trace.traceId
                const tokens =
                  trace.tokenBreakdown &&
                  safeBigIntToNumber(trace.tokenBreakdown.totalTokens)
                return (
                  <div key={id} className="border-b border-[var(--es-edge)]">
                    <div className="flex items-start gap-2.5">
                      <div className="pt-1.5">
                        <Check
                          checked={selection.has(id)}
                          disabled={busy}
                          onChange={(on) => {
                            const next = new Set(selection)
                            if (on) next.add(id)
                            else next.delete(id)
                            setSelection(next)
                            setProblem(undefined)
                          }}
                        >
                          <span className="sr-only">
                            Select trace {index + 1}
                          </span>
                        </Check>
                      </div>
                      <button
                        type="button"
                        aria-expanded={expanded === id}
                        onClick={() =>
                          setExpanded(expanded === id ? undefined : id)
                        }
                        className="group flex min-w-0 flex-1 items-center gap-2 py-2.5 text-left text-[13px] leading-5 text-brand-main-100 hover:text-brand-main-50"
                      >
                        <span className="min-w-0 flex-1">
                          <span className="line-clamp-2 [overflow-wrap:anywhere]">
                            {question(trace.traceInput) ||
                              'View captured conversation'}
                          </span>
                          <span
                            className={`${fieldHint} line-clamp-2 [overflow-wrap:anywhere]`}
                          >
                            {[
                              trace.servedModel ||
                                trace.llmModel ||
                                trace.requestedModel ||
                                trace.provider,
                              formatDuration(trace.totalDuration),
                              tokens
                                ? `${formatTokensCompact(tokens)} tokens`
                                : '',
                              trace.totalCost
                                ? formatCost(trace.totalCost)
                                : '',
                            ]
                              .filter(Boolean)
                              .join(' · ')}
                            {trace.startTime && (
                              <>
                                {' '}
                                · <RelativeTime value={trace.startTime} />
                              </>
                            )}
                          </span>
                        </span>
                        <ChevronDown
                          className="size-3.5 shrink-0 text-brand-main-400 group-aria-expanded:rotate-180"
                          aria-hidden
                        />
                      </button>
                    </div>
                    {expanded === id && <TracePreview trace={trace} />}
                  </div>
                )
              })}
            </>
          )}
        </SheetBody>
        <SheetFooter
          className={`${evaluationSheetSplitFooterClass} flex-wrap gap-y-1 px-4 sm:px-6`}
        >
          <div className="min-w-0">
            <Check
              checked={includeAnswer}
              onChange={setIncludeAnswer}
              disabled={busy}
            >
              Use captured answers as references
            </Check>
            <p className={fieldHint}>
              {includeAnswer
                ? 'Check each answer before treating it as correct.'
                : 'Only inputs and trace details will be copied.'}
            </p>
          </div>
          <div className="ml-auto flex items-center gap-2">
            <Button size="sm" variant="outline" onClick={close} disabled={busy}>
              Cancel
            </Button>
            <Button
              size="sm"
              disabled={busy || !selected.length}
              onClick={() => void save()}
            >
              {busy
                ? 'Importing…'
                : selected.length
                  ? `Import ${selected.length}`
                  : 'Import'}
            </Button>
          </div>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
