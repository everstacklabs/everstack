import { ui } from '@everstack/ui'
import { useState, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import {
  ArrowUpRight,
  Check,
  CircleUserRound,
  Layers,
  MessageSquareText,
  ScrollText,
  type LucideIcon,
} from 'lucide-react'
import { useEvalRun, useEvalRunItems } from '@/hooks/evaluations/use-evals'
import { useOrganizationId } from '@/hooks/evaluations/use-evaluation-org'
import { useRequestTrace } from '@/components/playground/use-run-trace'
import { TraceTree } from '@/components/traces/trace-tree-view'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { getTrace, getTraceByID } from '@/server/traces'
import type { AnnotationQueueItem } from '@/server/annotations'
import { replayMask } from '@/lib/replay-privacy'
import { InputDetails } from './input-details'
import { inputPreview, readable, scoresFor } from './results'
import { fieldHint } from './definition-fields'

const row = 'border-b border-[var(--es-edge)] px-4 py-3.5'
const link =
  'inline-flex shrink-0 items-center gap-1 font-medium text-brand-main-100 hover:underline'
function SourceRow({
  icon: Icon,
  label,
  children,
}: {
  icon: LucideIcon
  label: string
  children: ReactNode
}) {
  return (
    <div
      className={
        row + ' grid min-w-0 gap-2 @[480px]:grid-cols-[7rem_minmax(0,1fr)]'
      }
    >
      <div className="flex items-start gap-2 text-xs text-brand-main-300">
        <Icon size={14} className="mt-0.5" />
        {label}
      </div>
      <div className="min-w-0 select-text whitespace-pre-wrap text-[13px] leading-relaxed text-brand-main-100 [overflow-wrap:anywhere]">
        {children}
      </div>
    </div>
  )
}

function TraceLink({ id }: { id: string }) {
  return (
    <Link
      to="/observability/traces"
      search={{ trace: id }}
      target="_blank"
      rel="noopener noreferrer"
      className={link}
    >
      Open trace <ArrowUpRight size={13} />
    </Link>
  )
}

function SourceError({
  message,
  retry,
}: {
  message: string
  retry?: () => void
}) {
  return (
    <div
      className={
        row +
        ' flex flex-wrap items-center justify-between gap-2 text-[13px] text-brand-main-200'
      }
      role="alert"
    >
      {message}
      {retry && (
        <button className={QUIET_BUTTON} onClick={retry}>
          Try again
        </button>
      )}
    </div>
  )
}

function RunSource({ item }: { item: AnnotationQueueItem }) {
  const run = useEvalRun(item.evalRunId)
  const query = useEvalRunItems({
    runId: item.evalRunId,
    itemId: item.evalRunItemId,
    limit: 1,
  })
  const sample = query.data?.items.find((i) => i.id === item.evalRunItemId)
  const trace = useRequestTrace(
    sample?.traceId ? undefined : sample?.correlationId,
    sample?.updatedAt ? Number(sample.updatedAt.seconds) * 1000 : undefined,
  )
  const traceId = sample?.traceId || trace?.traceId
  const prompt = run.data?.evalConfig?.prompt_messages
  if (query.isPending)
    return <p className={row + ' ' + fieldHint}>Loading example…</p>
  if (query.isError || !sample)
    return (
      <SourceError
        message="This example is unavailable. It may have been deleted or your access may have changed."
        retry={() => void query.refetch()}
      />
    )
  const scores = scoresFor(sample)
  return (
    <>
      <div
        className={
          row +
          ' flex flex-wrap items-center justify-between gap-2 text-xs text-brand-main-300'
        }
      >
        <Link
          className={link + ' min-w-0 max-w-full shrink'}
          to="/evaluations/runs/$runId"
          params={{ runId: item.evalRunId }}
          search={{ item: sample.id }}
          target="_blank"
          rel="noopener noreferrer"
        >
          <span className="truncate">{run.data?.name || 'Evaluation run'}</span>
          <ArrowUpRight size={13} />
        </Link>
        {traceId && <TraceLink id={traceId} />}
      </div>
      <SourceRow icon={CircleUserRound} label="Input">
        {inputPreview(sample.input) || 'No input recorded'}
        <InputDetails value={sample.input} expanded />
      </SourceRow>
      {Array.isArray(prompt) && prompt.length > 0 && (
        <SourceRow icon={ScrollText} label="Prompt">
          <details>
            <summary className="cursor-pointer font-medium">
              View prompt template
            </summary>
            <div className="mt-2 rounded-md bg-[var(--es-hover)] p-3 font-mono text-xs">
              {readable({ messages: prompt })}
            </div>
          </details>
        </SourceRow>
      )}
      <SourceRow icon={MessageSquareText} label="Response">
        {readable(sample.output) || 'No response recorded'}
      </SourceRow>
      {readable(sample.expectedOutput) && (
        <SourceRow icon={Check} label="Expected">
          {readable(sample.expectedOutput)}
        </SourceRow>
      )}
      {scores.length > 0 && (
        <SourceRow icon={Layers} label="Scorers">
          <details>
            <summary className="cursor-pointer font-medium">
              Reveal automated scores
            </summary>
            {scores.map((s) => (
              <div key={s.name} className="mt-3">
                <span className="font-medium">
                  {s.name} · {s.label}
                </span>
                {s.detail && <p className={fieldHint}>{s.detail}</p>}
              </div>
            ))}
          </details>
        </SourceRow>
      )}
      <div
        className={
          row + ' flex flex-wrap gap-x-4 gap-y-1 text-xs text-brand-main-300'
        }
      >
        <span>{run.data?.evalTargetId}</span>
        {sample.latencyMs > 0n && (
          <span>{sample.latencyMs.toLocaleString()} ms</span>
        )}
        {typeof sample.tokenUsage?.total_tokens === 'number' && (
          <span>{sample.tokenUsage.total_tokens.toLocaleString()} tokens</span>
        )}
      </div>
    </>
  )
}

export function traceText(raw?: string) {
  if (!raw) return ''
  try {
    const parsed: unknown = JSON.parse(raw)
    return readable(
      Array.isArray(parsed) && parsed.some((p) => p?.role)
        ? { messages: parsed }
        : parsed,
    )
  } catch {
    return raw
  }
}

function TraceSource({ item }: { item: AnnotationQueueItem }) {
  const org = useOrganizationId()
  const [showTree, setShowTree] = useState(false)
  const [selected, setSelected] = useState(item.observationId)
  const id = item.traceId
  const trace = useQuery({
    queryKey: ['review-trace', org, id],
    queryFn: ({ signal }) => getTrace(id, { signal }),
    enabled: !!org && !!id,
    retry: false,
  })
  const spans = useQuery({
    queryKey: ['review-spans', org, id],
    queryFn: ({ signal }) => getTraceByID(id, { signal }),
    enabled: !!org && !!id,
    retry: false,
  })
  const span =
    spans.data?.find((s) => s.spanId === item.observationId) ??
    spans.data?.find((s) => !s.parentSpanId) ??
    spans.data?.[0]
  const detail = spans.data?.find((s) => s.spanId === selected)
  const attrs = span?.spanAttributes ?? {}
  const input = traceText(
    (item.observationId && attrs['trace.input']) ||
      trace.data?.traceInput ||
      attrs['trace.input'] ||
      attrs['llm.request.messages'] ||
      attrs['gen_ai.request.messages'] ||
      attrs['gen_ai.input.messages'] ||
      attrs['input.value'],
  )
  const output = traceText(
    (item.observationId && attrs['trace.output']) ||
      trace.data?.traceOutput ||
      attrs['trace.output'] ||
      attrs['llm.response.choices'] ||
      attrs['gen_ai.response.messages'] ||
      attrs['gen_ai.output.messages'] ||
      attrs['output.value'],
  )
  if (!id) return <SourceError message="This review has no linked trace." />
  return (
    <>
      <div className={row + ' flex items-center justify-between gap-3 text-xs'}>
        <div className="min-w-0 truncate text-brand-main-300">
          {trace.data?.llmModel || trace.data?.requestedModel || 'Trace'} · {id}
        </div>
        <TraceLink id={id} />
      </div>
      {trace.isPending || spans.isPending ? (
        <div className={row + ' ' + fieldHint}>Loading trace content…</div>
      ) : !input && !output ? (
        <SourceError
          message={
            trace.isError && spans.isError
              ? 'Could not load this trace. Check your access and try again.'
              : 'No recorded input or response is available for this trace.'
          }
          retry={() => {
            void trace.refetch()
            void spans.refetch()
          }}
        />
      ) : (
        <>
          <SourceRow icon={CircleUserRound} label="Input">
            {input || 'No input recorded'}
          </SourceRow>
          <SourceRow icon={MessageSquareText} label="Response">
            {output || 'No response recorded'}
          </SourceRow>
        </>
      )}
      {!!spans.data?.length && (
        <div className={row}>
          <button
            className={QUIET_BUTTON}
            aria-expanded={showTree}
            onClick={() => setShowTree(!showTree)}
          >
            <Layers />
            {showTree ? 'Hide' : 'Show'} trace tree · {spans.data.length} spans
          </button>
          {showTree && (
            <>
              <div className="mt-2 h-64 overflow-auto">
                <ui.TooltipProvider>
                  <TraceTree
                    traceId={id}
                    selectedSpanId={selected}
                    onSelectSpan={setSelected}
                  />
                </ui.TooltipProvider>
              </div>
              {detail && (
                <div className="flex flex-wrap items-center gap-3 border-t border-[var(--es-edge)] pt-2 text-xs text-brand-main-300">
                  <span className="truncate font-medium text-brand-main-50">
                    {detail.spanName}
                  </span>
                  <span>
                    {(Number(detail.duration) / 1e6).toLocaleString(undefined, {
                      maximumFractionDigits: 2,
                    })}{' '}
                    ms
                  </span>
                  <Link
                    to="/observability/traces"
                    search={{ trace: id, span: detail.spanId }}
                    target="_blank"
                    rel="noopener noreferrer"
                    className={link}
                  >
                    Inspect span <ArrowUpRight size={13} />
                  </Link>
                </div>
              )}
            </>
          )}
        </div>
      )}
    </>
  )
}

export function ReviewSource({ item }: { item: AnnotationQueueItem }) {
  return (
    <section
      {...replayMask}
      aria-label="Example to review"
      className="@container min-h-0 min-w-0 scrollbar-macos lg:overflow-y-auto"
    >
      {item.evalRunItemId ? (
        <RunSource item={item} />
      ) : (
        <TraceSource key={item.id} item={item} />
      )}
    </section>
  )
}
