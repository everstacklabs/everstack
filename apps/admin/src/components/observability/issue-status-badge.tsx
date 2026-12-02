import { IssueStatus, IssueCategory } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { cn } from '@everstack/utils/functions/cn'

// The feed stays near-monochrome: colour is reserved for the small status
// dot and label, so the data, not the palette, carries the page. These four
// labels are the only names a status goes by anywhere in the console.

type StatusMeta = { label: string; dot: string; text: string }

const STATUS_META: Record<number, StatusMeta> = {
  [IssueStatus.UNRESOLVED]: {
    label: 'Unresolved',
    dot: 'bg-white/45 light:bg-black/45',
    text: 'text-white/60 light:text-black/60',
  },
  [IssueStatus.REGRESSED]: { label: 'Regressed', dot: 'bg-warning-solid', text: 'text-warning' },
  [IssueStatus.RESOLVED]: { label: 'Resolved', dot: 'bg-success-solid', text: 'text-success' },
  [IssueStatus.IGNORED]: {
    label: 'Ignored',
    dot: 'bg-white/20 light:bg-black/20',
    text: 'text-white/40 light:text-black/40',
  },
}

export function statusMeta(status: IssueStatus): StatusMeta {
  return STATUS_META[status] ?? STATUS_META[IssueStatus.UNRESOLVED]!
}

export function issueStatusLabel(status: IssueStatus): string {
  return statusMeta(status).label
}

/** Status pill: neutral chip with the status dot and label. */
export function IssueStatusBadge({ status, className = '' }: { status: IssueStatus; className?: string }) {
  const meta = statusMeta(status)
  return (
    <span
      className={cn(
        'inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded border border-brand-main-700 bg-brand-main-800/40 px-1.5 py-0.5 text-[10px] font-medium',
        meta.text,
        className,
      )}
    >
      <span className={cn('size-1.5 rounded-full', meta.dot)} aria-hidden />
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

export function categoryLabel(category: IssueCategory): string {
  return CATEGORY_LABEL[category] ?? 'Other'
}

/** Neutral category chip, with no per-category colour. */
export function IssueCategoryBadge({ category, className = '' }: { category: IssueCategory; className?: string }) {
  return (
    <span
      className={cn(
        'inline-flex shrink-0 items-center whitespace-nowrap rounded border border-brand-main-700 bg-brand-main-800/40 px-1.5 py-0.5 text-[10px] font-medium text-white/50 light:text-black/50',
        className,
      )}
    >
      {categoryLabel(category)}
    </span>
  )
}

type SignalMeta = { label: string; dot: string; text: string; hint: string }

const SIGNAL_META: Record<'new' | 'regressed' | 'spiking', SignalMeta> = {
  new: {
    label: 'New',
    dot: 'bg-info-solid',
    text: 'text-info',
    hint: 'First seen inside this window (looking back over 30 days of retention).',
  },
  regressed: {
    label: 'Regressed',
    dot: 'bg-warning-solid',
    text: 'text-warning',
    hint: 'Resolved, then seen again.',
  },
  spiking: {
    label: 'Spiking',
    dot: 'bg-danger-solid',
    text: 'text-danger',
    hint: 'At least 10 events, and at least 3x the previous window of the same length.',
  },
}

export function signalMeta(signal: 'new' | 'regressed' | 'spiking'): SignalMeta {
  return SIGNAL_META[signal]
}

/**
 * A triage signal: New, Regressed or Spiking. Same chip as the status badge,
 * so the two never compete; `detail` adds a short suffix ("2h ago").
 */
export function IssueSignalBadge({
  signal,
  detail,
  className = '',
}: {
  signal: 'new' | 'regressed' | 'spiking'
  detail?: string
  className?: string
}) {
  const meta = SIGNAL_META[signal]
  return (
    <span
      title={meta.hint}
      className={cn(
        'inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded border border-brand-main-700 bg-brand-main-800/40 px-1.5 py-0.5 text-[10px] font-medium',
        meta.text,
        className,
      )}
    >
      <span className={cn('size-1.5 rounded-full', meta.dot)} aria-hidden />
      {meta.label}
      {detail && <span className="font-normal text-white/45 light:text-black/45">{detail}</span>}
    </span>
  )
}
