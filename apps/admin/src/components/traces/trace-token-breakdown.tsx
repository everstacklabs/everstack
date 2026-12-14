import type { Span } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { MessageSquare, Sparkles, Target, Zap, type LucideIcon } from 'lucide-react'
import { calculatePercentage, formatTokens } from '@/utils/trace-formatters'
import { traceTokenBreakdown } from '@/utils/trace-tokens'
import { meaningTint, tokenTint, vizTrack, type VizTint } from './trace-viz'

type Part = { label: string; tokens: number; tint: VizTint }
const card = 'bg-brand-main-600/10 rounded p-4 border border-brand-main-500'

function TokenDistribution({ label, icon: Icon, parts }: { label: string; icon: LucideIcon; parts: Part[] }) {
  const visible = parts.filter((p) => p.tokens > 0)
  const total = visible.reduce((sum, p) => sum + p.tokens, 0)
  if (!total) return null
  return (
    <div className={card}>
      <div className="flex items-center gap-2 mb-3">
        <Icon className="size-4 text-brand-main-400" />
        <span className="font-medium text-sm text-brand-main-50">{label}</span>
      </div>
      <div className={`h-2.5 rounded-full overflow-hidden flex gap-px mb-3 ${vizTrack}`}>
        {visible.map((part) => (
          <div
            key={part.label}
            className={`h-full ${part.tint.bar}`}
            style={{ flexGrow: part.tokens }}
            title={`${part.label} · ${formatTokens(part.tokens)}`}
          />
        ))}
      </div>
      <div className="flex flex-wrap gap-x-5 gap-y-2 text-xs">
        {visible.map((part) => (
          <div key={part.label} className="flex items-center gap-2">
            <span className={`size-2.5 rounded-sm shrink-0 ${part.tint.dot}`} />
            <span className="text-zinc-400">{part.label}</span>
            <span className={part.tint.text}>{formatTokens(part.tokens)}</span>
            <span className="text-zinc-500">({calculatePercentage(part.tokens, total)})</span>
          </div>
        ))}
      </div>
    </div>
  )
}

export function TraceTokenBreakdown({ spans }: { spans: Span[] }) {
  const { breakdown: b } = traceTokenBreakdown(spans)
  const maxMessage = b.perMessageTokens.reduce((max, value) => Math.max(max, value), 1)
  const hasOutputDetails = b.reasoningTokens + b.audioTokens + b.textTokens > 0
  return (
    <div className="space-y-4">
      {b.invalidSpans > 0 && (
        <p className="text-xs text-zinc-400">Excluded invalid token counts from {b.invalidSpans} {b.invalidSpans === 1 ? 'span' : 'spans'}.</p>
      )}
      {b.inconsistentTotals > 0 && (
        <p className="text-xs text-zinc-400">
          Some token totals are invalid or disagree with their input and output counts. Check the original spans before using the split.
        </p>
      )}
      {!b.inconsistentTotals && (
        <TokenDistribution label="Token distribution" icon={Zap} parts={[
          { label: 'Input', tokens: b.inputTokens, tint: tokenTint.input },
          { label: 'Output', tokens: b.outputTokens, tint: tokenTint.output },
          { label: 'Unsplit', tokens: b.unsplitTokens, tint: meaningTint.neutral },
        ]} />
      )}
      {b.unsplitTokens > 0 && (
        <p className="text-xs text-zinc-400">The reported total includes {formatTokens(b.unsplitTokens)} without an input or output breakdown.</p>
      )}
      {b.inputTokens > 0 && b.outputTokens > 0 && !b.unsplitTokens && !b.inconsistentTotals && (
        <p className="text-xs text-zinc-400">{(b.outputTokens / b.inputTokens).toFixed(2)} output tokens per input token</p>
      )}
      {b.cacheReadTokens + b.cacheWriteTokens > 0 && (
        <TokenDistribution label="Input token breakdown" icon={Target} parts={[
          { label: 'Fresh input', tokens: b.freshInputTokens, tint: tokenTint.input },
          { label: 'Cache reads', tokens: b.cacheReadTokens, tint: tokenTint.cached },
          { label: 'Cache writes', tokens: b.cacheWriteTokens, tint: meaningTint.tool },
        ]} />
      )}
      {b.cacheWrite1hTokens > 0 && (
        <p className="text-xs text-zinc-400">Cache writes include {formatTokens(b.cacheWrite1hTokens)} with a one-hour lifetime.</p>
      )}
      {hasOutputDetails && (
        <TokenDistribution label="Output token breakdown" icon={Sparkles} parts={[
          { label: 'Reasoning', tokens: b.reasoningTokens, tint: tokenTint.reasoning },
          { label: 'Audio', tokens: b.audioTokens, tint: tokenTint.audio },
          { label: 'Text', tokens: b.textTokens, tint: tokenTint.output },
          { label: 'Other output', tokens: b.otherOutputTokens, tint: meaningTint.neutral },
        ]} />
      )}
      {b.perMessageTokens.length > 0 && (
        <div className={card}>
          <div className="flex items-center gap-2 mb-3">
            <MessageSquare className={`size-4 ${tokenTint.input.text}`} />
            <span className="font-medium text-sm text-brand-main-50">Per-message token estimates</span>
          </div>
          <div className="space-y-2">
            {b.perMessageTokens.map((tokens, index) => (
              <div key={index} className="flex items-center gap-3">
                <span className="text-xs text-zinc-400 w-20">Message {index + 1}</span>
                <div className={`flex-1 h-2.5 rounded-full overflow-hidden ${vizTrack}`}>
                  <div className={`h-full rounded-full ${tokenTint.input.bar}`} style={{ width: `${(tokens / maxMessage) * 100}%` }} />
                </div>
                <span className="text-xs text-brand-main-50 text-right">{formatTokens(tokens)}</span>
              </div>
            ))}
          </div>
        </div>
      )}
      {!b.totalTokens && !b.invalidSpans && <p className="text-sm text-zinc-400">No token usage reported.</p>}
    </div>
  )
}
