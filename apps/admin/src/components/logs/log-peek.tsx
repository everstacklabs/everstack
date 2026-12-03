/**
 * The hover peek for a log line: what the line cannot show. The full
 * request and response (or the error), the models tried when a fallback ran,
 * streaming speed, and the full correlation ID with copy and trace actions.
 * Timestamp, provider and type are on the line already, so they are not
 * repeated. Clicking the line still opens the details sheet.
 */
import { useState } from 'react'
import dayjs from 'dayjs'
import relativeTime from 'dayjs/plugin/relativeTime'
import { Link } from '@tanstack/react-router'
import { ArrowUpRight, Check, CircleCheck, CircleX, Clock, Copy } from 'lucide-react'
import type { RequestLog } from '@everstack/proto/everstack/logs/v1/logs_pb'
import { cn } from '@everstack/utils/functions/cn'
import { capitalize } from '@everstack/utils/functions/capitalize'
import { safeBigIntToNumber, formatLatencyCompact } from '@/utils/trace-formatters'
import { QUIET_ICON_BUTTON } from '@/components/traces/saved-views'

dayjs.extend(relativeTime)

const num = (v: number | bigint | undefined) =>
  typeof v === 'bigint' ? safeBigIntToNumber(v) : Number(v ?? 0)

function logTime(log: RequestLog): number {
  return num(log.timestamp?.seconds) * 1000
}

function cost(v: number) {
  return `$${v.toFixed(4)}`
}

function Stat({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="min-w-0 px-3.5 py-2 not-first:border-l not-first:border-[var(--es-edge)]">
      <div className="text-[11px] text-brand-main-450">{label}</div>
      <div className="truncate text-[12.5px] text-brand-main-50 tabular-nums">{children}</div>
    </div>
  )
}

export function LogPeek({ log }: { log: RequestLog }) {
  const [copied, setCopied] = useState(false)
  const status = log.status === 'success' ? 'success' : log.status === 'error' ? 'error' : 'pending'
  const model = log.servedModel || log.model || 'Unknown model'
  const provider = log.provider ? capitalize(log.provider) : ''
  const attempts = log.attemptedModels ?? []
  const showChain = log.fallbackOccurred && attempts.length > 1
  const streaming =
    log.stream && log.streamingMetrics && num(log.streamingMetrics.ttftMs) > 0 ? log.streamingMetrics : null
  const request = log.requestText?.trim()
  const response = log.responseText?.trim()
  const isError = status === 'error'

  const copyId = async () => {
    try {
      await navigator.clipboard.writeText(log.correlationId)
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
    } catch {
      // clipboard unavailable outside secure contexts
    }
  }

  return (
    <div className="w-[600px] max-w-[calc(100vw-2rem)] overflow-hidden rounded-xl bg-brand-main-900 text-[13px] text-brand-main-200 shadow-[0_0_0_0.5px_var(--es-edge-strong),0_18px_44px_-10px_rgb(0_0_0/0.55)] light:bg-brand-main-950">
      <div className="flex items-center gap-2.5 px-3.5 pt-3 pb-2.5">
        <span
          className={cn(
            'inline-flex h-[22px] shrink-0 items-center gap-1.5 rounded-md pr-2 pl-1.5 text-xs font-medium',
            status === 'success' && 'bg-success-surface text-success',
            status === 'error' && 'bg-danger-surface text-danger',
            status === 'pending' && 'bg-warning-surface text-warning',
          )}
        >
          {status === 'success' ? (
            <CircleCheck className="size-3.5" />
          ) : status === 'error' ? (
            <CircleX className="size-3.5" />
          ) : (
            <Clock className="size-3.5" />
          )}
          {status === 'success' ? 'Success' : status === 'error' ? 'Error' : 'Pending'}
        </span>
        <span className="min-w-0 truncate font-medium text-brand-main-50">
          {model}
          {provider && <span className="font-normal text-brand-main-450"> via </span>}
          {provider}
        </span>
        {log.fallbackOccurred && (
          <span className="shrink-0 rounded-[5px] bg-warning-surface px-1.5 py-0.5 text-[11px] font-medium text-warning">
            fallback
          </span>
        )}
        <span className="ml-auto shrink-0 text-xs text-brand-main-450 tabular-nums">
          {formatLatencyCompact(log.latencyMs)} · {dayjs(logTime(log)).fromNow()}
        </span>
      </div>

      {showChain && (
        <div className="flex items-center gap-1.5 px-3.5 pb-2.5 text-xs">
          {attempts.map((m, i) => {
            const last = i === attempts.length - 1
            return (
              <span key={`${m}-${i}`} className="flex items-center gap-1.5">
                {i > 0 && <span className="text-brand-main-450">→</span>}
                <span
                  className={cn(
                    last && !isError
                      ? 'text-brand-main-50'
                      : 'text-brand-main-450 line-through decoration-danger-solid/60',
                  )}
                >
                  {m}
                </span>
              </span>
            )
          })}
          {log.requestedModel && (
            <span className="ml-auto truncate pl-3 text-brand-main-450">
              requested {log.requestedModel}, {isError ? 'all attempts failed' : `served on attempt ${attempts.length}`}
            </span>
          )}
        </div>
      )}

      {(request || response) && (
        <div className="grid grid-cols-[72px_1fr] gap-x-3 gap-y-2 border-t border-[var(--es-edge)] px-3.5 pt-2.5 pb-3">
          {request && (
            <>
              <div className="pt-px text-xs text-brand-main-450">Request</div>
              <div className="line-clamp-3 leading-normal break-words text-brand-main-50">{request}</div>
            </>
          )}
          {response && (
            <>
              <div className="pt-px text-xs text-brand-main-450">{isError ? 'Error' : 'Response'}</div>
              <div
                className={cn(
                  'line-clamp-3 leading-normal break-words',
                  isError
                    ? 'rounded bg-danger-surface px-2.5 py-1.5 text-danger shadow-[inset_2px_0_0_var(--color-danger-solid)]'
                    : 'text-brand-main-200',
                )}
              >
                {response}
              </div>
            </>
          )}
        </div>
      )}

      <div className="grid grid-cols-4 border-t border-[var(--es-edge)]">
        <Stat label="Tokens">
          {num(log.promptTokens).toLocaleString()} in · {num(log.completionTokens).toLocaleString()} out
        </Stat>
        <Stat label="Cost">{cost(log.cost)}</Stat>
        {streaming ? (
          <>
            <Stat label="First token">{formatLatencyCompact(streaming.ttftMs)}</Stat>
            <Stat label="Speed">
              {streaming.tokensPerSecond > 0 ? `${Math.round(streaming.tokensPerSecond)} tok/s` : '–'}
            </Stat>
          </>
        ) : (
          <>
            <Stat label="Type">{log.commandType || '–'}</Stat>
            <Stat label="Attempts">{log.attemptCount || 1}</Stat>
          </>
        )}
      </div>

      <div className="flex items-center gap-1.5 border-t border-[var(--es-edge)] bg-black/10 py-1.5 pr-2 pl-3.5 light:bg-brand-main-900">
        <span className="min-w-0 truncate font-mono text-[11.5px] text-brand-main-400">{log.correlationId}</span>
        <button type="button" aria-label="Copy correlation ID" onClick={copyId} className={cn(QUIET_ICON_BUTTON, 'size-6')}>
          {copied ? <Check className="size-3.5 text-success" /> : <Copy className="size-3.5" />}
        </button>
        <span className="flex-1" />
        {log.traceId && (
          <Link
            to="/observability/traces"
            search={{ trace: log.traceId } as never}
            className="inline-flex items-center gap-1 rounded px-1.5 text-[12.5px] text-brand-secondary-300 hover:text-brand-secondary-200"
          >
            Open trace <ArrowUpRight className="size-3" />
          </Link>
        )}
        <span className="ml-1 border-l border-[var(--es-edge-strong)] pl-2 text-xs text-brand-main-450">
          Click the row for details
        </span>
      </div>
    </div>
  )
}
