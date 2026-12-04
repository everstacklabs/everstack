import { Link } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { useAlertRulesQuiet } from '@/hooks/observability/use-alerts'
import { isFeatureGateError } from '@/lib/feature-gate-error'
import { issueAlertsSummary, sortIssueRules } from './issue-alerts'
import { QUIET_LINK } from './pane-ui'

/**
 * The issue's Alerts line in Details: whether issue alerts (new, regressed,
 * spike) are on for the workspace, with a link to change them. On a plan
 * without alerts it says so and links to the plans instead.
 */
export function IssueAlertsPanel() {
  const gate = useFeatureGate(FeatureKey.ALERTS)
  const rules = useAlertRulesQuiet(!gate.isBlocked)
  const gated = gate.isBlocked || isFeatureGateError(rules.error)

  if (gated) {
    return (
      <>
        <span className="text-brand-main-450">Not available on this edition</span>
        {gate.isCE ? (
          <a href="https://everstack.ai/pricing" target="_blank" rel="noopener noreferrer" className={QUIET_LINK}>
            See plans
          </a>
        ) : (
          <Link to="/settings/billing" search={{ upgrade_success: false, plan: undefined }} className={QUIET_LINK}>
            See plans
          </Link>
        )}
      </>
    )
  }
  if (rules.isLoading) return <span className="text-brand-main-450">Loading…</span>
  if (rules.error) return <span className="text-brand-main-450">Could not load the alert rules</span>

  const summary = issueAlertsSummary(sortIssueRules(rules.data ?? []))
  return (
    <>
      {summary.on ? (
        <span>
          {summary.on} <span className="text-success">on</span>
        </span>
      ) : null}
      {summary.off && <span className="text-brand-main-450">{summary.on ? `· ${summary.off}` : summary.off}</span>}
      <Link to="/observability/alerts" search={{ tab: 'rules' }} className={QUIET_LINK}>
        {summary.on ? 'Manage' : 'Set up'}
      </Link>
    </>
  )
}
