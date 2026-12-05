import { describe, expect, it } from 'vitest'
import {
  alertTimelineText,
  isIssueRule,
  issueEventCount,
  issueEventHeadline,
  issueAlertsSummary,
  issueEventKind,
  issuePath,
  parseSpikeThreshold,
  sortIssueRules,
} from './issue-alerts'

describe('issue alerts', () => {
  it('tells issue rules apart and orders them new, regressed, spike', () => {
    const rules = [
      { metric: 'issue.spike', name: 'Issue spiking' },
      { metric: 'error_rate', name: 'High error rate' },
      { metric: 'issue.new', name: 'New issue' },
      { metric: 'issue.regressed', name: 'Issue regressed' },
    ]
    expect(rules.filter(isIssueRule)).toHaveLength(3)
    expect(sortIssueRules(rules).map((r) => r.metric)).toEqual(['issue.new', 'issue.regressed', 'issue.spike'])
  })

  it('reads event subjects', () => {
    expect(issueEventKind('new:ab12')).toBe('new')
    expect(issueEventKind('regressed:ab12:1700000000000000')).toBe('regressed')
    expect(issueEventKind('spike:ab12:2026-12-01T09')).toBe('spike')
    expect(issueEventKind('eval_run:r1')).toBeNull()
    expect(issueEventKind('')).toBeNull()
    expect(issueEventHeadline('spike:ab12:2026-12-01T09')).toBe('Issue spiking')
    expect(issueEventHeadline('')).toBe('')
    expect(issueEventCount(1)).toBe('1 event')
    expect(issueEventCount(1234)).toBe('1,234 events')
    expect(issuePath('ab12')).toBe('/observability/issues/ab12')
  })

  it('words timeline entries', () => {
    expect(alertTimelineText('new', 'New issue')).toBe('sent the New issue alert')
    expect(alertTimelineText('regressed', '')).toBe('sent a regression alert')
    expect(alertTimelineText('spike', 'Issue spiking')).toBe('sent the Issue spiking alert')
  })

  it('parses a spike threshold', () => {
    expect(parseSpikeThreshold('10')).toBe(10)
    expect(parseSpikeThreshold(' 3 ')).toBe(3)
    for (const bad of ['0', '-1', '1.5', 'ten', '', '99999999']) expect(parseSpikeThreshold(bad)).toBeNull()
  })

  it('says which issue alerts are on and off in words', () => {
    const rule = (metric: string, enabled: boolean) => ({ metric, enabled })
    expect(issueAlertsSummary([rule('issue.new', false), rule('issue.regressed', false), rule('issue.spike', false)])).toEqual({
      on: '',
      off: 'Off for new, regressed and spiking',
    })
    expect(issueAlertsSummary([rule('issue.new', false), rule('issue.regressed', false), rule('issue.spike', true)])).toEqual({
      on: 'Spiking',
      off: 'new and regressed off',
    })
    expect(issueAlertsSummary([rule('issue.new', true), rule('issue.regressed', true), rule('issue.spike', true)])).toEqual({
      on: 'New, regressed and spiking',
      off: '',
    })
    expect(issueAlertsSummary([])).toEqual({ on: '', off: 'Off' })
  })
})
