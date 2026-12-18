/**
 * What the sidebar knows about the workspace, from hooks the console already
 * has. Nothing here is invented: every item maps to a real state, and the
 * sidebar shows nothing for a state it cannot read.
 *
 * Assistant: at most two items, ranked. A locked gateway, a paused gateway
 * and an expired free plan always show, whatever the cap. Together these
 * replace the banners and the onboarding checklist the old sidebar stacked
 * above its footer.
 *
 * Your stack: the agents and providers you made, and the setup steps not
 * done yet as outlined rows.
 */
import { useEffect, useMemo, useState } from 'react'
import {
  IssueSort,
  IssueStatus,
} from '@everstack/proto/everstack/issues/v1/issues_pb'
import {
  useLicenseInfo,
  useLicenseStatus,
} from '@/hooks/license/use-license-status'
import { useTrialStatus } from '@/hooks/license/use-trial-status'
import { useVersionCheck } from '@/hooks/use-version-check'
import { useOnboarding } from '@/hooks/use-onboarding'
import { useOnboardingStore } from '@/stores/onboarding-store'
import { useFeatureSet } from '@/hooks/use-features'
import { FeatureKey } from '@/config/features'
import { useAlertsSummary } from '@/hooks/observability/use-alerts'
import { useIssues } from '@/hooks/observability/use-issues'
import { useAgents } from '@/hooks/deployments/use-agents'
import { useActiveDeploymentAgentIds } from '@/hooks/deployments/use-agent-deployments'
import { useConfiguredProviders } from '@/hooks/vault/use-providers'
import { isUsableProvider } from '@/lib/first-request'

export type Tone = 'bad' | 'warn' | 'info'

export type AssistantAction =
  | { label: string; to: string; search?: Record<string, unknown> }
  | { label: string; href: string }
  | { label: string; onSelect: () => void }

export type AssistantItem = {
  id: string
  tone: Tone
  icon: string
  /** One line in the sidebar. */
  title: string
  /** The detail, in the hover panel. */
  text: string
  facts?: Array<[string, string, ('bad' | 'warn')?]>
  primary?: AssistantAction
  secondary?: AssistantAction
  dismiss?: () => void
  /** Shown whatever the cap. */
  critical?: boolean
}

const MAX_ITEMS = 2
/** Same key the update banner used, so a dismissal carries over. */
const UPDATE_DISMISS_PREFIX = 'evs-update-dismissed:'
const BILLING = {
  to: '/settings/billing',
  search: { upgrade_success: false, plan: undefined },
}

function compact(n: number): string {
  if (n >= 1_000_000)
    return `${(n / 1_000_000).toFixed(1).replace(/\.0$/, '')}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(1).replace(/\.0$/, '')}K`
  return String(n)
}

function readDismissed(key: string) {
  try {
    return !!key && sessionStorage.getItem(key) === '1'
  } catch {
    return false
  }
}

/** The last 24 hours, fixed when the shell mounts so the query key stays put. */
const DAY_MS = 24 * 60 * 60 * 1000
const WINDOW_STEP_MS = 5 * 60 * 1000

/** The last 24 hours, moved forward every five minutes so new issues show. */
/**
 * The last day, with both ends on a WINDOW_STEP_MS boundary (the end rounded
 * up, so nothing recent falls outside). Every mount inside one step builds
 * the same query key, so the sidebar remounting (entering or leaving a
 * project) reads the cached counts instead of blanking until a refetch.
 */
export function dayWindow(now = Date.now()) {
  const to = new Date(Math.ceil(now / WINDOW_STEP_MS) * WINDOW_STEP_MS)
  return { from: new Date(to.getTime() - DAY_MS), to }
}

function useDayWindow() {
  const [w, setW] = useState(() => dayWindow())
  useEffect(() => {
    const id = setInterval(() => {
      setW((prev) => {
        const next = dayWindow()
        return next.to.getTime() === prev.to.getTime() ? prev : next
      })
    }, 30_000)
    return () => clearInterval(id)
  }, [])
  return w
}

export function useAssistantItems(): { shown: AssistantItem[]; total: number } {
  const { isLocked, isSpendBlocked } = useLicenseInfo()
  const { data: license } = useLicenseStatus()
  const { data: trial } = useTrialStatus()
  const featureSet = useFeatureSet()
  const version = useVersionCheck()
  const onboarding = useOnboarding()
  const dismissOnboarding = useOnboardingStore((s) => s.dismiss)
  const window24 = useDayWindow()

  // Both of these stay off while the gateway is locked: its RPCs refuse, and
  // a refusal must not reach the sign-out path.
  const alertsOn = !isLocked && !!featureSet?.has(FeatureKey.ALERTS)
  const { data: alerts } = useAlertsSummary({ enabled: alertsOn })
  const { data: issues } = useIssues(
    {
      ...window24,
      statusFilter: IssueStatus.UNSPECIFIED,
      limit: 5,
      sort: IssueSort.RECENT,
    },
    { enabled: !isLocked, windowKey: 'sidebar-24h' },
  )

  const updateKey = version.serverVersion
    ? `${UPDATE_DISMISS_PREFIX}${version.serverVersion}`
    : ''
  const [updateDismissed, setUpdateDismissed] = useState(() =>
    readDismissed(updateKey),
  )

  return useMemo(() => {
    const items: AssistantItem[] = []

    if (isLocked) {
      items.push({
        id: 'locked',
        tone: 'bad',
        icon: 'lucide:lock',
        title: 'Gateway locked',
        text: 'Your gateway is locked because of license limits. Upgrade your plan to restore access.',
        primary: { label: 'Upgrade plan', ...BILLING },
        critical: true,
      })
    }
    if (isSpendBlocked) {
      items.push({
        id: 'spend',
        tone: 'warn',
        icon: 'lucide:triangle-alert',
        title: 'Usage limit reached',
        text: 'Gateway requests are paused. Upgrade your plan, or wait for the limit to reset.',
        primary: { label: 'Upgrade plan', ...BILLING },
        critical: true,
      })
    }
    const trialActive = trial?.mode === 'trial' && trial.active === true
    if (trialActive && trial.expired) {
      items.push({
        id: 'trial-expired',
        tone: 'warn',
        icon: 'lucide:clock',
        title: 'Free plan limit reached',
        text: "You've reached your free plan limits. Upgrade to keep using every feature.",
        primary: { label: 'Upgrade plan', ...BILLING },
        critical: true,
      })
    }

    if (
      version.updateAvailable &&
      !updateDismissed &&
      !readDismissed(updateKey)
    ) {
      items.push({
        id: 'update',
        tone: 'info',
        icon: 'lucide:sparkles',
        title: 'Update available',
        text: 'A newer version of Everstack is ready. Reloading upgrades this tab; unsaved work in it is lost.',
        facts: [
          ['Version', `${version.bundleVersion} → ${version.serverVersion}`],
        ],
        primary: { label: 'Reload', onSelect: () => window.location.reload() },
        dismiss: () => {
          try {
            if (updateKey) sessionStorage.setItem(updateKey, '1')
          } catch {
            // Not remembered; hidden for this page.
          }
          setUpdateDismissed(true)
        },
      })
    }

    const firing = alerts?.firingCount ?? 0
    if (firing > 0) {
      items.push({
        id: 'alerts',
        tone: 'bad',
        icon: 'solar:bell-linear',
        title: firing === 1 ? '1 alert firing' : `${firing} alerts firing`,
        text: 'An alert rule crossed its threshold. Acknowledge it, or open the rule to see what tripped it.',
        facts: [
          ['Firing', String(firing), 'bad'],
          ['Acknowledged', String(alerts?.acknowledgedCount ?? 0)],
          ['Rules on', String(alerts?.enabledRules ?? 0)],
        ],
        primary: { label: 'Open alerts', to: '/observability/alerts' },
      })
    }

    if (onboarding.isVisible) {
      const next = onboarding.launchSteps.find((s) => !s.complete)
      if (next) {
        items.push({
          id: `onboarding-${next.id}`,
          tone: 'info',
          icon: stepIcon(next),
          title: next.label,
          text: next.description,
          facts: [
            [
              'Setup',
              `${onboarding.launchCompletedCount} of ${onboarding.launchSteps.length} done`,
            ],
          ],
          primary: { label: next.actionLabel || 'Start', to: next.href },
          secondary: { label: 'Setup guide', to: '/' },
          dismiss: dismissOnboarding,
        })
      }
    }

    const spiking = issues?.issues?.find((i) => i.isSpiking)
    // Open issues, as the Issues page counts them: regressions are reported
    // apart from unresolved ones but are open too.
    const unresolved =
      (issues?.statusCounts?.unresolved ?? 0) +
      (issues?.statusCounts?.regressed ?? 0)
    if (spiking) {
      items.push({
        id: `issue-${spiking.fingerprint}`,
        tone: 'warn',
        icon: 'lucide:bug',
        title: spiking.title || 'An issue is spiking',
        text: 'This issue is happening more often than usual in the last 24 hours.',
        facts: [
          ['Events', compact(Number(spiking.count ?? 0n)), 'warn'],
          ...(spiking.model
            ? [['Model', spiking.model] as [string, string]]
            : []),
          ...(spiking.where
            ? [['Where', spiking.where] as [string, string]]
            : []),
        ],
        primary: {
          label: 'Open issue',
          to: `/observability/issues/${encodeURIComponent(spiking.fingerprint)}`,
        },
        secondary: { label: 'All issues', to: '/observability/issues' },
      })
    } else if (unresolved > 0) {
      items.push({
        id: 'issues',
        tone: 'warn',
        icon: 'lucide:bug',
        title:
          unresolved === 1
            ? '1 open issue'
            : `${compact(unresolved)} open issues`,
        text: 'Errors seen in the last 24 hours that nobody has resolved yet.',
        facts: [
          ['Unresolved', compact(unresolved), 'warn'],
          ['Regressed', compact(issues?.statusCounts?.regressed ?? 0)],
        ],
        primary: { label: 'Open issues', to: '/observability/issues' },
      })
    }

    // Free plan or trial usage near its token limit. The org menu always
    // shows the usage bar; this only speaks up when it is nearly full.
    const tokensUsed = trialActive
      ? Number(trial.tokensUsed ?? 0n)
      : (license?.usage?.total_tokens ?? 0)
    const tokenLimit = trialActive
      ? Number(trial.tokenLimit ?? 0n)
      : (license?.license?.usage_limits?.find((l) => l.type === 'TOKENS')
          ?.limit ?? 0)
    const onFreePlan =
      trialActive ||
      (license?.license?.active === true && license.license.is_paid === false)
    if (onFreePlan && !trial?.expired && tokenLimit > 0) {
      const pct = Math.min(100, Math.round((tokensUsed / tokenLimit) * 100))
      if (pct >= 80) {
        items.push({
          id: 'tokens',
          tone: 'warn',
          icon: 'lucide:gauge',
          title: `Token usage at ${pct}%`,
          text: 'Your free plan is close to its token limit. Requests stop when it is reached.',
          facts: [
            [
              'Used',
              `${compact(tokensUsed)} of ${compact(tokenLimit)}`,
              'warn',
            ],
          ],
          primary: { label: 'Upgrade plan', ...BILLING },
        })
      }
    }

    const critical = items.filter((i) => i.critical)
    const rest = items.filter((i) => !i.critical)
    const shown = [
      ...critical,
      ...rest.slice(0, Math.max(0, MAX_ITEMS - critical.length)),
    ]
    return { shown, total: items.length }
  }, [
    isLocked,
    isSpendBlocked,
    trial,
    version,
    updateDismissed,
    updateKey,
    alerts,
    onboarding,
    dismissOnboarding,
    issues,
    license,
  ])
}

export type StackItem =
  | {
      kind: 'agent'
      id: string
      name: string
      model: string
      description: string
      enabled: boolean
      deployed: boolean
    }
  | {
      kind: 'provider'
      id: string
      name: string
      active: boolean
      models: number
      available: number
    }

const MAX_AGENTS = 4
const MAX_PROVIDERS = 2

/** Setup steps in the sidebar's icon set (the home page keeps its own). */
const STEP_ICON: Record<string, string> = {
  provider: 'lucide:plug',
  agent: 'lucide:bot',
  sandbox: 'lucide:box',
  'api-key': 'lucide:key-round',
  test: 'lucide:send',
}

export function stepIcon(step: { id: string; icon?: string }) {
  return STEP_ICON[step.id] ?? step.icon ?? 'lucide:circle-dashed'
}

export function useStack() {
  const { data: agents } = useAgents()
  const deployed = useActiveDeploymentAgentIds()
  const { data: providers } = useConfiguredProviders()
  const onboarding = useOnboarding()

  return useMemo(() => {
    const allAgents = agents ?? []
    const sorted = [...allAgents].sort(
      (a, b) =>
        Number(b.updatedAt?.seconds ?? 0n) - Number(a.updatedAt?.seconds ?? 0n),
    )
    const agentItems: StackItem[] = sorted.slice(0, MAX_AGENTS).map((a) => ({
      kind: 'agent',
      id: a.id,
      name: a.name || 'Untitled agent',
      model: a.model,
      description: a.description,
      enabled: a.enabled,
      deployed: deployed.has(a.id),
    }))
    const usable = (providers?.providers ?? []).filter(isUsableProvider)
    const providerItems: StackItem[] = usable
      .slice(0, MAX_PROVIDERS)
      .map((p) => ({
        kind: 'provider',
        id: p.catalog?.name ?? p.catalog?.displayName ?? 'provider',
        name: p.catalog?.displayName || p.catalog?.name || 'Provider',
        active: p.isActive === true,
        models: p.configuredModelsCount ?? 0,
        available: p.availableModelsCount ?? 0,
      }))

    // Setup steps not done yet, except the next one: the assistant offers it.
    const pending = onboarding.isVisible
      ? onboarding.launchSteps
          .filter((s) => !s.complete)
          .slice(1)
          .map((s) => ({ ...s, icon: stepIcon(s) }))
      : []

    return {
      items: [...agentItems, ...providerItems],
      moreAgents: Math.max(0, allAgents.length - MAX_AGENTS),
      setup: pending,
      setupProgress: onboarding.isVisible
        ? `${onboarding.launchCompletedCount} of ${onboarding.launchSteps.length}`
        : null,
    }
  }, [agents, deployed, providers, onboarding])
}
