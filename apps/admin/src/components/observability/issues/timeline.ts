/**
 * Pure helpers for the issue timeline: what each entry says and which icon
 * marks it. Kept free of React so they can be tested.
 */
import { TimelineKind, type TimelineEntry } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { githubTimelineVerb } from './github'
import { alertTimelineText } from './issue-alerts'

export const MAX_COMMENT_LENGTH = 10_000

/** Characters as the server counts them (code points, not UTF-16 units). */
export function commentLength(body: string): number {
  return [...body.trim()].length
}

/** A body the server would accept: not blank, at most 10,000 characters. */
export function commentSendable(body: string): boolean {
  const n = commentLength(body)
  return n > 0 && n <= MAX_COMMENT_LENGTH
}

/** Cmd+Enter on macOS, Ctrl+Enter elsewhere: send. */
export function isSendShortcut(e: { key: string; metaKey: boolean; ctrlKey: boolean }): boolean {
  return e.key === 'Enter' && (e.metaKey || e.ctrlKey)
}

export const TIMELINE_ICON: Record<string, string> = {
  resolved: 'lucide:check',
  ignored: 'lucide:bell-off',
  reopened: 'lucide:rotate-ccw',
  assigned: 'lucide:user',
  unassigned: 'lucide:user-x',
  'label-added': 'lucide:tag',
  'label-removed': 'lucide:tag',
  comment: 'lucide:message-square',
  deleted: 'lucide:message-square-x',
  first_seen: 'lucide:flag',
  regressed: 'lucide:triangle-alert',
  github: 'mdi:github',
  alert: 'lucide:bell-ring',
}

/** The icon key for an entry. */
export function timelineIcon(e: Pick<TimelineEntry, 'kind' | 'action' | 'deleted'>): string {
  switch (e.kind) {
    case TimelineKind.COMMENT:
      return TIMELINE_ICON[e.deleted ? 'deleted' : 'comment']!
    case TimelineKind.LABEL:
      return TIMELINE_ICON[e.action === 'removed' ? 'label-removed' : 'label-added']!
    case TimelineKind.FIRST_SEEN:
      return TIMELINE_ICON.first_seen!
    case TimelineKind.REGRESSED:
      return TIMELINE_ICON.regressed!
    case TimelineKind.GITHUB:
      return TIMELINE_ICON.github!
    case TimelineKind.ALERT:
      return TIMELINE_ICON.alert!
    default:
      return TIMELINE_ICON[e.action] ?? 'lucide:dot'
  }
}

/**
 * The sentence after the actor for a non-comment entry ("resolved this
 * issue"), or the whole sentence for a derived one ("First seen"). Comments
 * render their body instead; a deleted one reads "deleted a comment".
 */
export function timelineText(
  e: Pick<TimelineEntry, 'kind' | 'action' | 'fromStatus' | 'assignee' | 'label' | 'deleted'> & {
    url?: string
    alertRuleName?: string
  },
): string {
  switch (e.kind) {
    case TimelineKind.STATUS:
      switch (e.action) {
        case 'resolved':
          return 'resolved this issue'
        case 'ignored':
          return 'ignored this issue'
        case 'reopened':
          return e.fromStatus === 'ignored' ? 'stopped ignoring this issue' : 'reopened this issue'
        default:
          return e.action || 'changed the status'
      }
    case TimelineKind.ASSIGNMENT:
      return e.action === 'unassigned' ? 'removed the assignee' : e.assignee ? `assigned it to ${e.assignee}` : 'assigned it'
    case TimelineKind.LABEL:
      return e.action === 'removed' ? `removed the label ${e.label}` : `added the label ${e.label}`
    case TimelineKind.COMMENT:
      return e.deleted ? 'comment deleted' : 'commented'
    case TimelineKind.FIRST_SEEN:
      return 'First seen'
    case TimelineKind.REGRESSED:
      return 'Regressed: seen again after it was resolved'
    case TimelineKind.GITHUB:
      // The reference itself (owner/repo#12) follows as a link.
      return githubTimelineVerb(e.action, e.url ?? '')
    case TimelineKind.ALERT:
      return alertTimelineText(e.action, e.alertRuleName ?? '')
    default:
      return ''
  }
}

/**
 * The marker a deleted comment leaves. It names whose comment it was: the
 * author or a workspace admin may have deleted it.
 */
export function deletedCommentText(author: string): string {
  return author === 'You' ? 'Your comment was deleted' : `A comment from ${author || 'a teammate'} was deleted`
}

/** Derived entries have no actor: the sentence stands alone. */
export function isDerived(e: Pick<TimelineEntry, 'kind'>): boolean {
  return e.kind === TimelineKind.FIRST_SEEN || e.kind === TimelineKind.REGRESSED
}

const CODE_PREFIX =
  /^(canceled|unknown|invalid_argument|deadline_exceeded|not_found|already_exists|permission_denied|resource_exhausted|failed_precondition|aborted|out_of_range|unimplemented|internal|unavailable|data_loss|unauthenticated):\s*/

/**
 * A refused write's message as the server wrote it: the gateway prefixes
 * the status code ("not_found: comment not found"), which says nothing to
 * the reader.
 */
export function cleanWriteError(message: string): string {
  return message.replace(CODE_PREFIX, '').trim() || 'Something went wrong.'
}
