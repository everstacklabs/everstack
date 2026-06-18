import { IssueStatus, IssueCategory } from '@everstack/proto/everstack/issues/v1/issues_pb'

// Triage-status chip. Colors follow the design tokens used in outcomes
// (getStatusBadgeClass): emerald = good, amber = watch, red = bad, slate = muted.
const STATUS_META: Record<number, { label: string; cls: string; pulse?: boolean }> = {
  [IssueStatus.UNRESOLVED]: {
    label: 'Unresolved',
    cls: 'bg-red-500/15 text-red-300 border-red-500/25',
    pulse: true,
  },
  [IssueStatus.RESOLVED]: {
    label: 'Resolved',
    cls: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/25',
  },
  [IssueStatus.IGNORED]: {
    label: 'Ignored',
    cls: 'bg-brand-main-500/30 text-brand-main-200 border-brand-main-500/25',
  },
  [IssueStatus.REGRESSED]: {
    label: 'Regressed',
    cls: 'bg-amber-500/15 text-amber-300 border-amber-500/25',
    pulse: true,
  },
}

export function IssueStatusBadge({ status }: { status: IssueStatus }) {
  const meta = STATUS_META[status] ?? STATUS_META[IssueStatus.UNRESOLVED]
  return (
    <span
      className={`inline-flex items-center gap-1 rounded border px-1.5 py-0.5 text-[10px] font-medium uppercase tracking-wide ${meta.cls}`}
    >
      {meta.pulse && <span className="h-1.5 w-1.5 rounded-full bg-current" />}
      {meta.label}
    </span>
  )
}

const CATEGORY_LABEL: Record<number, string> = {
  [IssueCategory.RATE_LIMIT]: 'Rate limit',
  [IssueCategory.CONTEXT_LENGTH]: 'Context length',
  [IssueCategory.PROVIDER_5XX]: 'Provider 5xx',
  [IssueCategory.GUARDRAIL_BLOCK]: 'Guardrail',
  [IssueCategory.TOOL_ERROR]: 'Tool error',
  [IssueCategory.TIMEOUT]: 'Timeout',
  [IssueCategory.AUTH]: 'Auth',
  [IssueCategory.PARSE_ERROR]: 'Parse error',
  [IssueCategory.OTHER]: 'Other',
}

export function IssueCategoryBadge({ category }: { category: IssueCategory }) {
  const label = CATEGORY_LABEL[category] ?? 'Other'
  return (
    <span className="inline-flex items-center rounded border border-brand-main-600 bg-brand-main-800/50 px-1.5 py-0.5 text-[10px] font-medium uppercase tracking-wide text-white/60">
      {label}
    </span>
  )
}
