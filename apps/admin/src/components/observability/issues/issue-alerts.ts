/**
 * Pure helpers for issue alerts (issue.new, issue.regressed, issue.spike):
 * which alert rules are issue rules, how their events and timeline entries
 * read. Kept free of React so they can be tested.
 */

export const ISSUE_ALERT_METRICS = ['issue.new', 'issue.regressed', 'issue.spike'] as const
export type IssueAlertMetric = (typeof ISSUE_ALERT_METRICS)[number]

/** The built-in issue rules' keys, in the order the console lists them. */
const METRIC_ORDER: Record<string, number> = { 'issue.new': 0, 'issue.regressed': 1, 'issue.spike': 2 }

/** Whether an alert rule is an issue alert rule. */
export function isIssueRule(rule: { metric: string }): boolean {
  return rule.metric.startsWith('issue.')
}

/** Issue rules first by kind (new, regressed, spike), then by name. */
export function sortIssueRules<T extends { metric: string; name: string }>(rules: readonly T[]): T[] {
  return rules
    .filter(isIssueRule)
    .slice()
    .sort((a, b) => (METRIC_ORDER[a.metric] ?? 9) - (METRIC_ORDER[b.metric] ?? 9) || a.name.localeCompare(b.name))
}

/** What an issue rule notifies about, in a few words. */
export function issueRuleSummary(metric: string): string {
  switch (metric) {
    case 'issue.new':
      return 'An error group is seen for the first time.'
    case 'issue.regressed':
      return 'A resolved issue happens again. Once per regression.'
    case 'issue.spike':
      return 'Events jump to 3 times the window before. At most once an hour per issue.'
    default:
      return ''
  }
}

/** The kind of issue alert an event subject records, or null for any other event. */
export function issueEventKind(subject: string): 'new' | 'regressed' | 'spike' | null {
  const kind = subject.split(':', 1)[0]
  return kind === 'new' || kind === 'regressed' || kind === 'spike' ? kind : null
}

/** The headline for an issue alert event. */
export function issueEventHeadline(subject: string): string {
  switch (issueEventKind(subject)) {
    case 'new':
      return 'New issue'
    case 'regressed':
      return 'Issue regressed'
    case 'spike':
      return 'Issue spiking'
    default:
      return ''
  }
}

/** Events in the window an issue alert event counted ("1 event", "12 events"). */
export function issueEventCount(value: number): string {
  const n = Math.round(value)
  return `${n.toLocaleString('en-US')} ${n === 1 ? 'event' : 'events'}`
}

/** The console path of the issue an alert event is about. */
export function issuePath(fingerprint: string): string {
  return `/observability/issues/${encodeURIComponent(fingerprint)}`
}

/** The timeline sentence after the actor for an alert entry. */
export function alertTimelineText(action: string, ruleName: string): string {
  const what =
    action === 'regressed' ? 'a regression alert' : action === 'spike' ? 'a spike alert' : action === 'new' ? 'a new issue alert' : 'an alert'
  return ruleName ? `sent ${what} through ${ruleName}` : `sent ${what}`
}

/** Spike windows the console offers, in seconds. */
export const SPIKE_WINDOWS: ReadonlyArray<{ value: number; label: string }> = [
  { value: 900, label: '15 minutes' },
  { value: 1800, label: '30 minutes' },
  { value: 3600, label: '1 hour' },
  { value: 21600, label: '6 hours' },
  { value: 86400, label: '24 hours' },
]

/** A spike threshold as typed: a whole number of at least 1, or null. */
export function parseSpikeThreshold(raw: string): number | null {
  const t = raw.trim()
  if (!/^\d+$/.test(t)) return null
  const n = Number(t)
  return n >= 1 && n <= 1_000_000 ? n : null
}
