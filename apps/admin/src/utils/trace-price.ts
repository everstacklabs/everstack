// The list, rich trace, session, user and dashboard APIs all return a USD
// subtotal. Coverage distinguishes a measured zero from no price evidence.
export type CostRecord = {
  totalCost: number
  pricedSpanCount?: number | bigint
  unpricedSpanCount?: number | bigint
}

// Older gateways expose only the split. Prefer the reported total because
// some calls have no split at all.
export function sessionTokenCount(session?: {
  totalTokens?: bigint
  totalInputTokens: bigint
  totalOutputTokens: bigint
}) {
  return session?.totalTokens || (session?.totalInputTokens ?? 0n) + (session?.totalOutputTokens ?? 0n)
}

export type TracePrice =
  | { status: 'priced' | 'partial'; amount: number }
  | { status: 'unpriced' | 'unavailable'; amount?: undefined }

export function tracePrice(row?: CostRecord): TracePrice {
  if (!row || !Number.isFinite(row.totalCost) || row.totalCost < 0) return { status: 'unavailable' }
  const missing = Number(row.unpricedSpanCount) > 0
  if (row.totalCost > 0 || Number(row.pricedSpanCount) > 0) {
    return { amount: row.totalCost, status: missing ? 'partial' : 'priced' }
  }
  return { status: missing ? 'unpriced' : 'unavailable' }
}

export function summarizeTracePrices(rows: readonly CostRecord[]): TracePrice {
  let amount: number | undefined
  let missing = false
  for (const row of rows) {
    const cost = tracePrice(row)
    if (cost.amount != null) amount = (amount ?? 0) + cost.amount
    if (cost.status === 'unpriced' || cost.status === 'partial') missing = true
  }
  if (amount == null) return { status: missing ? 'unpriced' : 'unavailable' }
  return { amount, status: missing ? 'partial' : 'priced' }
}

export function costChange(before: CostRecord, after: CostRecord) {
  const a = tracePrice(before)
  const b = tracePrice(after)
  return a.status === 'priced' && b.status === 'priced' ? b.amount - a.amount : undefined
}

/** Never round a positive amount to zero. */
export function formatTraceCost(cost: number): string {
  if (!Number.isFinite(cost) || cost < 0) return 'Unavailable'
  if (cost > 0 && cost < 0.00001) return '<$0.00001'
  return `$${cost.toFixed(5)}`
}

export function formatTracePrice(row?: CostRecord) {
  const cost = tracePrice(row)
  if (cost.amount == null) return cost.status === 'unpriced' ? 'Unpriced' : 'Unavailable'
  return formatTraceCost(cost.amount) + (cost.status === 'partial' ? ' (partial)' : '')
}
