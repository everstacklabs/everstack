import { IssueStatus, IssueCategory } from '@everstack/proto/everstack/issues/v1/issues_pb'

// The names and hints a status, a category and a triage signal go by
// everywhere in the console. The Issues pages draw them as plain text;
// colour is reserved for the signals that mean something.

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
