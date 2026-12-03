import { Link } from '@tanstack/react-router'
import { Iconify } from '@everstack/ui/icons'
import { cn } from '@everstack/utils/functions/cn'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { useAlertRulesQuiet } from '@/hooks/observability/use-alerts'
import { isFeatureGateError } from '@/lib/feature-gate-error'
import { sortIssueRules } from './issue-alerts'

const LINK = 'text-[11px] text-white/70 hover:text-white hover:underline light:text-black/70 light:hover:text-black'

/**
 * The issue detail's alerts panel: whether issue alerts (new, regressed,
 * spike) are on for the workspace, with a link to change them. On a plan
 * without alerts it says so and links to the plans instead.
 */
export function IssueAlertsPanel() {
  const gate = useFeatureGate(FeatureKey.ALERTS)
  const rules = useAlertRulesQuiet(!gate.isBlocked)
  const gated = gate.isBlocked || isFeatureGateError(rules.error)

}

function IssueAlertRules({ rules }: { rules: { id: string; name: string; metric: string; enabled: boolean }[] }) {
  const on = rules.filter((r) => r.enabled).length
  return (
    <div className="space-y-2">
      {rules.length > 0 && (
        <ul className="space-y-1">
          {rules.map((r) => (
            <li key={r.id} className="flex items-center justify-between gap-2 text-[11px]">
              <span className="flex min-w-0 items-center gap-2">
                <span
                  aria-hidden
                  className={cn('size-1.5 shrink-0 rounded-full', r.enabled ? 'bg-success-solid' : 'bg-white/20 light:bg-black/20')}
                />
                <span className="truncate text-white/75 light:text-black/75">{r.name}</span>
              </span>
              <span className={r.enabled ? 'text-success' : 'text-white/35 light:text-black/35'}>{r.enabled ? 'On' : 'Off'}</span>
            </li>
          ))}
        </ul>
      )}
      <p className="text-[11px] leading-relaxed text-white/45 light:text-black/45">
        {on === 0
          ? 'Issue alerts are off. Turn them on to hear about new, regressed and spiking issues.'
          : 'Each notification is added to this timeline.'}
      </p>
      <Link to="/observability/alerts" search={{ tab: 'rules' }} className={LINK}>
        {on === 0 ? 'Set up issue alerts' : 'Manage issue alerts'}
      </Link>
    </div>
  )
}
