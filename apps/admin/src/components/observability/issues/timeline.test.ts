import { describe, expect, it } from 'vitest'
import { TimelineKind } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { cleanWriteError, commentLength, deletedCommentText, commentSendable, isDerived, isSendShortcut, timelineIcon, timelineText } from './timeline'

const base = { kind: TimelineKind.STATUS, action: '', fromStatus: '', assignee: '', label: '', deleted: false }

describe('timelineText', () => {
  it('says what changed', () => {
    expect(timelineText({ ...base, action: 'resolved' })).toBe('resolved this issue')
    expect(timelineText({ ...base, action: 'reopened', fromStatus: 'ignored' })).toBe('stopped ignoring this issue')
    expect(timelineText({ ...base, action: 'reopened', fromStatus: 'resolved' })).toBe('reopened this issue')
    expect(timelineText({ ...base, kind: TimelineKind.ASSIGNMENT, action: 'assigned', assignee: 'sam@example.com' })).toBe(
      'assigned it to sam@example.com',
    )
    expect(timelineText({ ...base, kind: TimelineKind.ASSIGNMENT, action: 'unassigned' })).toBe('removed the assignee')
    expect(timelineText({ ...base, kind: TimelineKind.LABEL, action: 'added', label: 'p1' })).toBe('added the label p1')
    expect(timelineText({ ...base, kind: TimelineKind.LABEL, action: 'removed', label: 'p1' })).toBe('removed the label p1')
    expect(timelineText({ ...base, kind: TimelineKind.COMMENT, deleted: true })).toBe('comment deleted')
    expect(timelineText({ ...base, kind: TimelineKind.FIRST_SEEN })).toBe('First seen')
    expect(deletedCommentText('You')).toBe('Your comment was deleted')
    expect(deletedCommentText('sam@example.com')).toBe('A comment from sam@example.com was deleted')
    expect(isDerived({ kind: TimelineKind.REGRESSED })).toBe(true)
    expect(isDerived({ kind: TimelineKind.COMMENT })).toBe(false)
  })

  it('marks each kind with its icon', () => {
    expect(timelineIcon({ kind: TimelineKind.COMMENT, action: '', deleted: true })).toBe('lucide:message-square-x')
    expect(timelineIcon({ kind: TimelineKind.STATUS, action: 'ignored', deleted: false })).toBe('lucide:bell-off')
    expect(timelineIcon({ kind: TimelineKind.STATUS, action: 'unknown', deleted: false })).toBe('lucide:dot')
    expect(timelineIcon({ kind: TimelineKind.ALERT, action: 'new', deleted: false })).toBe('lucide:bell-ring')
  })

  it('names the rule an alert entry went out through', () => {
    expect(timelineText({ ...base, kind: TimelineKind.ALERT, action: 'spike', alertRuleName: 'Issue spiking' })).toBe(
      'sent a spike alert through Issue spiking',
    )
    expect(isDerived({ kind: TimelineKind.ALERT })).toBe(false)
  })
})

describe('comment rules', () => {
  it('counts characters like the server and refuses blank or over-long bodies', () => {
    expect(commentLength('  éé \n')).toBe(2)
    expect(commentLength('\u{1F600}')).toBe(1)
    expect(commentSendable('   \n ')).toBe(false)
    expect(commentSendable('x'.repeat(10_000))).toBe(true)
    expect(commentSendable('x'.repeat(10_001))).toBe(false)
  })

  it('sends on Cmd or Ctrl with Enter only', () => {
    expect(isSendShortcut({ key: 'Enter', metaKey: true, ctrlKey: false })).toBe(true)
    expect(isSendShortcut({ key: 'Enter', metaKey: false, ctrlKey: true })).toBe(true)
    expect(isSendShortcut({ key: 'Enter', metaKey: false, ctrlKey: false })).toBe(false)
    expect(isSendShortcut({ key: 'a', metaKey: true, ctrlKey: false })).toBe(false)
  })
})

describe('cleanWriteError', () => {
  it('drops the status code the gateway puts in front', () => {
    expect(cleanWriteError('not_found: comment not found')).toBe('comment not found')
    expect(cleanWriteError('failed_precondition: an issue can have at most 10 labels')).toBe('an issue can have at most 10 labels')
    expect(cleanWriteError('label: must be lowercase')).toBe('label: must be lowercase')
    expect(cleanWriteError('')).toBe('Something went wrong.')
  })
})
