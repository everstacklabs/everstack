import { evaluationSheetContentClass } from '@/components/evaluations/evaluation-form'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { ArrowLeft, ArrowRight, ListChecks, Play } from 'lucide-react'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { cn } from '@everstack/utils/functions/cn'
import { usePermissions } from '@/hooks/auth'
import {
  activeReviewQueues,
  useAnnotationQueues,
  useAddItemToQueue,
} from '@/hooks/evaluations/use-annotations'
import { useRequestTrace } from '@/components/playground/use-run-trace'
import { usePlaygroundStore } from '@/stores/playground-store'
import {
  QuietIconButton,
  QUIET_BUTTON,
} from '@/components/layout/shell/toolbar-controls'
import { PageViews } from '@/components/layout/shell/page-views'
import { JsonViewer } from '@/ui/json-viewer'
import { InferenceEstimate } from '@/components/deployments/inference-estimate'
import { InputDetails } from './input-details'
import { inputPreview, readable, replayExample, scoresFor } from './results'
import type { EvalRun, EvalRunItem } from '@/server/evals'

const { Sheet, SheetHeader, SheetBody, SheetContent, SheetTitle } = ui
const section = 'space-y-2 border-b border-[var(--es-edge)] px-5 py-4'
const caption = 'text-xs font-medium text-brand-main-300'

export function ReviewAction({
  traceId,
  exampleId,
  scorerId,
}: {
  traceId?: string
  exampleId?: string
  scorerId?: string
}) {
  const { can } = usePermissions()
  const [open, setOpen] = useState(false)
  const queues = useAnnotationQueues(open)
  const active = activeReviewQueues(queues.data, scorerId)
  const add = useAddItemToQueue()
  return (
    <ui.Popover open={open} onOpenChange={setOpen}>
      <ui.PopoverTrigger asChild>
        <button className={QUIET_BUTTON}>
          <ListChecks />
          Send to review
        </button>
      </ui.PopoverTrigger>
      <ui.PopoverContent className="es-floating max-h-72 w-64 overflow-y-auto p-2 text-[13px]">
        {queues.isPending ? (
          <p className="p-2">Loading queues…</p>
        ) : queues.isError ? (
          <button
            className={QUIET_BUTTON}
            onClick={() => void queues.refetch()}
          >
            Retry loading queues
          </button>
        ) : (
          active.map((q) => (
            <button
              type="button"
              key={q.id}
              className={cn(QUIET_BUTTON, 'w-full')}
              disabled={add.isPending}
              onClick={() =>
                add.mutate(
                  { queueId: q.id, traceId, evalRunItemId: exampleId },
                  {
                    onSuccess: () => {
                      setOpen(false)
                      toast.success('Added to review')
                    },
                    onError: (err) => toast.error(err.message),
                  },
                )
              }
            >
              <span className="truncate">{q.name}</span>
              {scorerId && q.scoreConfigIds.includes(scorerId) && (
                <span className="ml-auto shrink-0 text-xs text-brand-main-300">
                  Same measure
                </span>
              )}
            </button>
          ))
        )}
        {can('resource:create') && (
          <Link
            to="/evaluations/annotation-queues/new"
            search={{ example: exampleId, trace: traceId, scorer: scorerId }}
            className={QUIET_BUTTON}
          >
            Create a queue
          </Link>
        )}
        {!can('resource:create') && queues.isSuccess && !active.length && (
          <p className="p-2">No active queues available</p>
        )}
      </ui.PopoverContent>
    </ui.Popover>
  )
}

function Content({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className={section}>
      <h3 className={caption}>{title}</h3>
      <div className="select-text whitespace-pre-wrap break-words text-[13px] leading-relaxed text-brand-main-100">
        {children}
      </div>
    </section>
  )
}

export function EvalItemSheet({
  item,
  run,
  onClose,
  onPrevious,
  onNext,
}: {
  item: EvalRunItem
  run: EvalRun
  onClose: () => void
  onPrevious?: () => void
  onNext?: () => void
}) {
  const { can } = usePermissions()
  const navigate = useNavigate()
  const title = useRef<HTMLHeadingElement>(null)
  const [view, setView] = useState<'response' | 'raw'>('response')
  const time = item.updatedAt
    ? Number(item.updatedAt.seconds) * 1000
    : undefined
  const trace = useRequestTrace(
    item.traceId ? undefined : item.correlationId,
    time,
  )
  const traceId = item.traceId || trace?.traceId
  const scores = scoresFor(item)
  const recorded = (item.answerInference?.inputTokens ?? 0n) + (item.answerInference?.outputTokens ?? 0n)
  const total = recorded > 0n
    ? Number(recorded)
    : item.tokenUsage?.total_tokens ?? item.tokenUsage?.totalTokens
  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (
        e.altKey ||
        e.ctrlKey ||
        e.metaKey ||
        (e.target as HTMLElement).closest(
          'input,textarea,[role="menu"],[contenteditable="true"]',
        )
      )
        return
      const move =
        e.key === 'ArrowDown'
          ? onNext
          : e.key === 'ArrowUp'
            ? onPrevious
            : undefined
      if (move) {
        e.preventDefault()
        move()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onNext, onPrevious])
  return (
    <Sheet
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <SheetContent
        onOpenAutoFocus={(event) => {
          event.preventDefault()
          title.current?.focus()
        }}
        side="right"
        className={`${evaluationSheetContentClass} sm:max-w-[680px]`}
      >
        <SheetHeader className="min-w-0 flex-1">
          <div className="flex items-center gap-1">
            <QuietIconButton
              label="Previous example"
              icon={<ArrowLeft />}
              disabled={!onPrevious}
              onClick={onPrevious}
            />
            <QuietIconButton
              label="Next example"
              icon={<ArrowRight />}
              disabled={!onNext}
              onClick={onNext}
            />
            <SheetTitle
              ref={title}
              tabIndex={-1}
              className="ml-1 truncate outline-none"
            >
              Example · {item.status}
            </SheetTitle>
            <ui.SheetDescription className="sr-only">
              Inspect the input, response and scores. Use the previous and next
              buttons to move between examples.
            </ui.SheetDescription>
          </div>
        </SheetHeader>
        <div className="flex flex-wrap items-center justify-between gap-1 border-b border-[var(--es-edge)] px-4 py-2">
          <PageViews<'response' | 'raw'>
            value={view}
            tabs={[
              { key: 'response', label: 'Response' },
              { key: 'raw', label: 'JSON' },
            ]}
            label="Example view"
            onChange={setView}
          />
          <div className="flex flex-wrap items-center gap-1">
            {can('resource:edit') &&
              (item.status === 'completed' ? (
                <ReviewAction exampleId={item.id} />
              ) : (
                traceId && <ReviewAction traceId={traceId} />
              ))}
            {can('resource:create') && (
              <button
                type="button"
                className={QUIET_BUTTON}
                onClick={() => {
                  usePlaygroundStore
                    .getState()
                    .stageConversation(replayExample(run, item))
                  void navigate({ to: '/evaluations/playground' })
                }}
              >
                <Play />
                Try in Playground
              </button>
            )}
          </div>
        </div>
        <SheetBody
          className="min-h-0 flex-1 overflow-y-auto p-0 scrollbar-macos"
          key={item.id}
        >
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-[var(--es-edge)] px-5 py-3 text-xs tabular-nums text-brand-main-300">
            <span>{run.evalTargetId}</span>
            {item.latencyMs > 0n && (
              <span>{item.latencyMs.toLocaleString()} ms</span>
            )}
            {typeof total === 'number' && total > 0 && (
              <span>{total.toLocaleString()} answer tokens</span>
            )}
            <InferenceEstimate label="Answer" receipt={item.answerInference} legacyAmount={item.cost} />
            {item.gradingInference && (
              <InferenceEstimate label="Grading" receipt={item.gradingInference} />
            )}
            {traceId && (
              <Link
                to="/observability/traces"
                search={{ trace: traceId }}
                className="text-brand-main-100 underline underline-offset-4"
              >
                Open trace
              </Link>
            )}
          </div>
          {item.error && (
            <div
              role="alert"
              className="break-words border-b border-danger-border bg-danger-surface px-5 py-3 text-[13px] text-danger"
            >
              {item.error}
            </div>
          )}
          {view === 'response' ? (
            <>
              <Content title="Input">
                {inputPreview(item.input) || 'No input recorded'}
                <InputDetails value={item.input} expanded />
              </Content>
              <Content title="Response">
                {readable(item.output) || 'No response recorded'}
              </Content>
              {readable(item.expectedOutput) && (
                <Content title="Expected answer">
                  {readable(item.expectedOutput)}
                </Content>
              )}
              {!!scores.length && (
                <section className={section}>
                  <h3 className={caption}>Scores and reasons</h3>
                  {scores.map((s) => (
                    <div
                      key={s.name}
                      className="rounded-md bg-[var(--es-hover)] px-3 py-2 text-[13px]"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2 font-medium">
                        <span className="break-words">{s.name}</span>
                        <span
                          className={
                            s.low ? 'text-danger' : 'text-brand-main-100'
                          }
                        >
                          {s.label}
                        </span>
                      </div>
                      {s.detail && (
                        <p className="mt-1 whitespace-pre-wrap break-words leading-relaxed text-brand-main-200">
                          {s.detail}
                        </p>
                      )}
                    </div>
                  ))}
                </section>
              )}
            </>
          ) : (
            <div className="p-4">
              <JsonViewer
                data={{
                  input: item.input,
                  output: item.output,
                  expectedOutput: item.expectedOutput,
                  scores: item.scores,
                  usage: item.tokenUsage,
                  error: item.error,
                  traceId,
                }}
              />
            </div>
          )}
        </SheetBody>
      </SheetContent>
    </Sheet>
  )
}
