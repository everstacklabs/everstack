/**
 * Pure helpers for an issue's diagnosis: the backtick text convention, where
 * each suggested action leads, and the span chain's "passed up" reading.
 * Kept free of React so they can be tested.
 */
import { isSpanError, isSpanOk } from '@/utils/span-status'

export type TextSegment = { code: boolean; text: string }

/**
 * Diagnosis text is plain text in which a pair of backticks marks inline
 * code. A backtick without a partner, and an empty pair, stay as written.
 */
export function inlineCodeSegments(text: string): TextSegment[] {
  const out: TextSegment[] = []
  const push = (code: boolean, value: string) => {
    if (!value) return
    const last = out[out.length - 1]
    if (last && last.code === code && !code) last.text += value
    else out.push({ code, text: value })
  }
  let rest = text
  for (;;) {
    const open = rest.indexOf('`')
    const close = open < 0 ? -1 : rest.indexOf('`', open + 1)
    if (close < 0) break
    if (close === open + 1) {
      // An empty pair is not code; keep both characters.
      push(false, rest.slice(0, close + 1))
    } else {
      push(false, rest.slice(0, open))
      push(true, rest.slice(open + 1, close))
    }
    rest = rest.slice(close + 1)
  }
  push(false, rest)
  return out
}

/** The same text for places that cannot draw code: paired backticks dropped. */
export function plainDiagnosisText(text: string): string {
  return inlineCodeSegments(text)
    .map((s) => s.text)
    .join('')
}

export type DiagnosisActionTarget =
  | { type: 'agent'; agentId: string }
  | { type: 'gateway_fallback' }
  | { type: 'guardrails' }
  | { type: 'provider_keys' }
  | { type: 'external'; href: string }

/**
 * Where a diagnosis action leads, or null to hide it: a kind this console
 * does not know, an agent action without an agent, or an outside link that
 * is not https.
 */
export function diagnosisActionTarget(action: { kind: string; params?: Record<string, string> }): DiagnosisActionTarget | null {
  const params = action.params ?? {}
  switch (action.kind) {
    case 'change_agent_model': {
      const agentId = (params.agent_id ?? '').trim()
      return agentId ? { type: 'agent', agentId } : null
    }
    case 'gateway_fallback':
      return { type: 'gateway_fallback' }
    case 'guardrails':
      return { type: 'guardrails' }
    case 'provider_keys':
      return { type: 'provider_keys' }
    case 'external': {
      const href = safeExternalUrl(params.url)
      return href ? { type: 'external', href } : null
    }
    default:
      return null
  }
}

function safeExternalUrl(raw: string | undefined): string | null {
  if (!raw) return null
  try {
    const url = new URL(raw.trim())
    return url.protocol === 'https:' ? url.toString() : null
  } catch {
    return null
  }
}

type CrumbLike = {
  spanId: string
  parentSpanId: string
  name: string
  statusCode: string
  statusMessage: string
}

export type ChainRow<C extends CrumbLike> = {
  crumb: C
  state: 'error' | 'ok' | 'unset'
  /**
   * The span this one's error came from: a failing span below it whose
   * message this one's message repeats. The row then says so instead of
   * printing the same error twice.
   */
  passedUpFrom?: string
}

/**
 * The latest event's spans as the "Where it failed" chain, in the order the
 * server returned them. Spans are linked by parent id, not by position: the
 * span that passes an error up is often separated from its source by spans
 * that carry no message at all.
 */
export function spanChain<C extends CrumbLike>(crumbs: readonly C[]): ChainRow<C>[] {
  const byId = new Map<string, C>()
  for (const c of crumbs) if (c.spanId) byId.set(c.spanId, c)

  // Depth below `ancestor`, or 0 when `c` is not under it.
  const depthUnder = (c: C, ancestor: C): number => {
    let depth = 0
    let cur: C | undefined = c
    const seen = new Set<string>()
    while (cur && cur.parentSpanId && !seen.has(cur.spanId)) {
      seen.add(cur.spanId)
      depth += 1
      if (cur.parentSpanId === ancestor.spanId) return depth
      cur = byId.get(cur.parentSpanId)
    }
    return 0
  }

  return crumbs.map((crumb) => {
    const state = isSpanError(crumb.statusCode) ? 'error' : isSpanOk(crumb.statusCode) ? 'ok' : 'unset'
    const row: ChainRow<C> = { crumb, state }
    const message = crumb.statusMessage.trim()
    if (state !== 'error' || !message || !crumb.spanId) return row
    let source: { name: string; depth: number } | undefined
    for (const other of crumbs) {
      if (other === crumb || !isSpanError(other.statusCode)) continue
      // Every string contains the empty one, so a span without a message is never a source.
      const theirs = other.statusMessage.trim()
      if (!theirs || !message.includes(theirs)) continue
      const depth = depthUnder(other, crumb)
      if (depth > 0 && (!source || depth > source.depth)) source = { name: other.name, depth }
    }
    if (source) row.passedUpFrom = source.name
    return row
  })
}
