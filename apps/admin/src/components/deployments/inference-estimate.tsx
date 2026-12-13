import type { InferenceReceipt } from '@everstack/proto/everstack/usage/v1/inference_pb'
import { formatTraceCost } from '@/utils/trace-cost'

// Keep historical rows with no price separate from a recorded free cache hit.
export function InferenceEstimate({
  receipt,
  label = 'Model',
  legacyAmount,
}: {
  receipt?: InferenceReceipt
  label?: 'Model' | 'Answer' | 'Grading'
  legacyAmount?: number
}) {
  if (!receipt) {
    return (
      <span className="text-[11px] text-brand-main-400">
        {label} estimate {legacyAmount && legacyAmount > 0 ? formatTraceCost(legacyAmount) : 'unavailable'}
      </span>
    )
  }

  const { estimatedUsd, knownSubtotalUsd, unpricedCalls, calls } = receipt
  const count = receipt.callCount || calls.length
  const amount = estimatedUsd != null
    ? `${label} estimate ${formatTraceCost(estimatedUsd)}`
    : knownSubtotalUsd > 0
      ? `${label === 'Model' ? 'Known' : label + ' known'} subtotal ${formatTraceCost(knownSubtotalUsd)}`
      : `${label} estimate unavailable`

  return (
    <details className="min-w-0 text-[11px] tabular-nums text-brand-main-300">
      <summary className="cursor-pointer hover:text-brand-main-100">
        <span>{amount}</span>
        {count > 0 && <span> · {count} {count === 1 ? 'call' : 'calls'}</span>}
        {unpricedCalls > 0 && (
          <span> · {unpricedCalls} unpriced {unpricedCalls === 1 ? 'call' : 'calls'}</span>
        )}
      </summary>
      <div className="mt-1.5 max-w-lg space-y-1.5">
        <p>Provider estimates exclude wallet fees, allowances and refunds.</p>
        {receipt.cacheWrite1hTokens > 0 && (
          <p>{receipt.cacheWrite1hTokens.toLocaleString()} of the cache write tokens used a one-hour lifetime.</p>
        )}
        {count > calls.length && <p>Some call details were omitted from this summary.</p>}
        <ol className="max-h-64 divide-y divide-[var(--es-edge)] overflow-y-auto">
          {calls.map((call) => (
            <li key={call.attemptId} className="py-1.5">
              <div className="flex justify-between gap-2 text-brand-main-100">
                <span className="break-all">{[call.provider, call.model].filter(Boolean).join(' / ') || 'Unknown model'}</span>
                <span className="shrink-0 font-mono">
                  {call.estimatedUsd == null ? 'Unavailable' : formatTraceCost(call.estimatedUsd)}
                </span>
              </div>
              <div>
                {call.usageEstimated && 'Estimated usage · '}
                {call.inputTokens.toLocaleString()} in · {call.outputTokens.toLocaleString()} out
                {call.internal && ' · Internal'}
              </div>
              <div className="break-all text-brand-main-400">
                {call.source === 'gateway.cache' ? 'Gateway cache hit' : call.reason.replaceAll('_', ' ')}
                {call.pricedModel && call.pricedModel !== call.model && ` · Priced as ${call.pricedModel}`}
                {call.rateVersion && ` · Rate ${call.rateVersion}`}
              </div>
            </li>
          ))}
        </ol>
      </div>
    </details>
  )
}
