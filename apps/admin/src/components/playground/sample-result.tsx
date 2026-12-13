import { replayBlock } from '@/lib/replay-privacy'
import { useState } from 'react'
import { Link } from '@tanstack/react-router'
import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import {
  Activity,
  Copy,
  Database,
  GitCompare,
  Loader2,
  Square,
  RotateCcw,
  CornerDownRight,
  Check,
} from 'lucide-react'
import { Button, toast } from '@everstack/ui/components'
import { AddToDatasetDialog } from '@/components/evaluations/add-to-dataset-dialog'
import {
  isRunning,
  type CellState,
  usePlaygroundRunStore,
} from '@/stores/playground-run-store'
import { letter, taskName, ModelMark, shortName } from './task-editor'
import { RunUsage } from './run-usage'
import { useRunTrace } from './use-run-trace'

export function Turn({
  results,
  fromTrace,
  selected,
  onChoose,
  onRetry,
}: {
  results: CellState[]
  fromTrace?: string
  selected?: CellState | null
  onChoose?: (reply: CellState) => void
  onRetry?: (reply: CellState) => void
}) {
  const base = useRunTrace(results.length > 1 ? results[0] : undefined)
  const prompts = results.map(
    (r) =>
      r.request?.messages
        .slice()
        .reverse()
        .find((m) => m.role === 'user')?.text ?? '',
  )
  const same = prompts.every((p) => p === prompts[0])
  return (
    <article className="space-y-6">
      {same && prompts[0] && (
        <div className="ml-auto w-fit max-w-[90%] whitespace-pre-wrap rounded-2xl rounded-br-sm bg-brand-main-800 px-4 py-3 text-sm leading-6 [overflow-wrap:anywhere]">
          {prompts[0]}
        </div>
      )}
      <div
        className="grid items-start gap-4"
        style={{
          gridTemplateColumns: 'repeat(auto-fit,minmax(min(100%, 310px),1fr))',
        }}
      >
        {results.map((r, i) => (
          <Response
            key={r.request?.variant.id}
            run={r}
            index={i}
            compare={results.length > 1}
            prompt={!same ? prompts[i] : undefined}
            fromTrace={fromTrace}
            baseTrace={i > 0 ? base?.traceId : undefined}
            selected={r === selected}
            onChoose={onChoose}
            onRetry={onRetry}
          />
        ))}
      </div>
    </article>
  )
}

function Response({
  run,
  index,
  compare,
  prompt,
  fromTrace,
  baseTrace,
  selected,
  onChoose,
  onRetry,
}: {
  run: CellState
  index: number
  compare: boolean
  prompt?: string
  fromTrace?: string
  baseTrace?: string
  selected: boolean
  onChoose?: (reply: CellState) => void
  onRetry?: (reply: CellState) => void
}) {
  const [save, setSave] = useState(false)
  const [raw, setRaw] = useState(false)
  const summary = useRunTrace(run)
  const trace = summary?.traceId
  const request = run.request
  if (!request) return null
  const running = isRunning(run)
  const task = request.variant
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(run.text)
      toast.success('Response copied')
    } catch {
      toast.error('Could not copy response')
    }
  }
  return (
    <section
      className={
        'min-w-0 [overflow-wrap:anywhere] ' +
        (compare
          ? 'rounded-xl border p-4 ' +
            (selected
              ? 'border-[var(--es-selected-border)]'
              : 'border-brand-main-600')
          : '')
      }
    >
      {prompt && (
        <p className="mb-4 whitespace-pre-wrap border-b border-brand-main-700 pb-4 text-sm">
          {prompt}
        </p>
      )}
      <header className="mb-3 flex items-center gap-2 text-[13px] font-medium">
        <ModelMark model={task.model} />
        <span className="truncate">
          {compare && letter(index) + ' · '}
          {shortName(taskName(task))}
        </span>
        <span
          role="status"
          className="ml-auto flex items-center gap-2 text-xs font-normal text-brand-main-100"
        >
          {running && (
            <>
              <Loader2 className="size-3 animate-spin" />
              {run.status === 'scoring' ? 'Scoring' : 'Generating'}
              <button
                aria-label="Stop response"
                onClick={() => usePlaygroundRunStore.getState().stop(task.id)}
              >
                <Square className="size-3.5" />
              </button>
            </>
          )}
          {run.status === 'aborted' && 'Stopped'}
          {run.text && !running && (
            <button
              onClick={() => setRaw(!raw)}
              className="hover:text-brand-main-50"
            >
              {raw ? 'Formatted' : 'Raw'}
            </button>
          )}
        </span>
      </header>
      {run.error && (
        <p role="alert" className="text-sm text-danger light:text-rose-700">
          {run.error}
        </p>
      )}
      {run.status === 'done' && !run.text && (
        <p className="text-sm text-brand-main-100">
          The model returned an empty response.
        </p>
      )}
      <div className="space-y-3 overflow-x-auto text-sm leading-6 [&_a]:text-brand-main-50 [&_a]:underline [&_pre]:overflow-auto [&_pre]:rounded-lg [&_pre]:bg-brand-main-800 [&_pre]:p-3 [&_code]:text-xs [&_ul]:list-disc [&_ol]:list-decimal [&_ul]:pl-5 [&_ol]:pl-5 [&_th]:border [&_td]:border [&_td]:p-2 [&_th]:p-2 [&_h2]:font-semibold [&_h3]:font-semibold">
        {raw || running || task.outputFormat === 'json_object' ? (
          <div className="whitespace-pre-wrap">{run.text}</div>
        ) : (
          <Markdown
            skipHtml
            remarkPlugins={[remarkGfm]}
            components={{
              img: ({ alt }) => <span>{alt}</span>,
              a: ({ href, children }) => (
                <a
                  {...replayBlock}
                  href={href}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  {children}
                </a>
              ),
            }}
          >
            {run.text}
          </Markdown>
        )}
      </div>
      {run.finishReason && run.finishReason !== 'stop' && (
        <p className="mt-2 text-xs text-brand-main-100">
          Finish reason · {run.finishReason}
        </p>
      )}
      {run.scoringError && (
        <p
          role="alert"
          className="mt-3 text-xs text-danger light:text-rose-700"
        >
          Scoring failed. {run.scoringError}
        </p>
      )}
      {Object.entries(run.scores ?? {}).map(([name, value]) => (
        <div
          key={name}
          className="mt-2 flex justify-between gap-2 border-t border-brand-main-700 pt-2 text-xs"
        >
          <span>{name}</span>
          {typeof value === 'object' ? JSON.stringify(value) : String(value)}
        </div>
      ))}
      {!running && (
        <div className="mt-4 flex flex-wrap items-center gap-2">
          {compare && onChoose && run.status === 'done' && run.text && (
            <Button
              size="xs"
              variant={selected ? 'default' : 'outline'}
              onClick={() => onChoose(run)}
            >
              {selected ? (
                <Check className="size-3.5" />
              ) : (
                <CornerDownRight className="size-3.5" />
              )}
              {selected ? 'Selected' : 'Continue with ' + letter(index)}
            </Button>
          )}
          {onRetry && (
            <Button
              variant="transparent"
              size="xs"
              onClick={() => onRetry(run)}
            >
              <RotateCcw className="size-3.5" />
              Retry
            </Button>
          )}
          <details className="min-w-0 text-xs text-brand-main-100 open:basis-full">
            <summary className="cursor-pointer">Request</summary>
            <pre className="mt-2 max-h-60 overflow-auto whitespace-pre-wrap rounded-md bg-brand-main-900 p-3">
              {JSON.stringify(
                {
                  model: task.model,
                  workflow: task.workflow?.name,
                  temperature: task.temperature,
                  topP: task.topP,
                  maxTokens: task.maxTokens,
                  outputFormat: task.outputFormat,
                  messages: request.messages,
                },
                null,
                2,
              )}
            </pre>
          </details>
        </div>
      )}
      {run && (
        <footer className="flex flex-wrap items-center gap-2 mt-4 text-xs text-brand-main-100">
          <div className="flex w-full flex-wrap gap-x-4 gap-y-1 font-mono text-[11px]">
            {run.ttftMs != null && <span>{run.ttftMs} ms first token</span>}
            {run.durationMs != null && (
              <span>{(run.durationMs / 1000).toFixed(2)} s total</span>
            )}
            <RunUsage cell={run} summary={summary} />
          </div>
          {run.text && (
            <Button size="xs" variant="transparent" onClick={copy}>
              <Copy className="size-3.5" />
              Copy
            </Button>
          )}
          {run.status === 'done' && (
            <Button
              size="xs"
              variant="transparent"
              onClick={() => setSave(true)}
            >
              <Database className="size-3.5" />
              Add to dataset
            </Button>
          )}
          {run.correlationId && (
            <Link
              to="/observability/traces"
              search={{
                trace,
                correlationId: trace ? undefined : run.correlationId,
              }}
              className="inline-flex items-center gap-1 text-brand-main-50"
            >
              <Activity className="size-3.5" />
              Trace
            </Link>
          )}
          {trace && (baseTrace || fromTrace) && (
            <Link
              to="/observability/traces/compare"
              search={{ a: baseTrace || fromTrace, b: trace }}
              className="inline-flex items-center gap-1 text-brand-main-50"
            >
              <GitCompare className="size-3.5" />
              {baseTrace ? 'Compare traces' : 'Compare with original'}
            </Link>
          )}
        </footer>
      )}
      {save && request && (
        <AddToDatasetDialog
          open
          onOpenChange={setSave}
          sourceLabel="playground run"
          payload={{
            input: {
              messages: request.messages.map((m) => ({
                role: m.role,
                content: m.text,
              })),
            },
            expectedOutput: { content: run.text },
            metadata: { source: 'playground', model: request.variant.model },
            sourceTraceId: trace,
          }}
        />
      )}
    </section>
  )
}
