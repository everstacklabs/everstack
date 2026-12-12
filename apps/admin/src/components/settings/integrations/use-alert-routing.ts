import { useCallback, useMemo } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { timestampDate } from '@everstack/client'
import {
  useAlertEvents,
  useAlertRulesQuiet,
  useNotificationTargets,
  useOrganizationId,
} from '@/hooks/observability/use-alerts'
import { getAlertRule, updateAlertRule, type AlertEvent, type AlertRule, type NotificationTarget } from '@/server/alerts'
import { isFeatureGateError } from '@/lib/feature-gate-error'
import { computeRouting, type RoutingEvent, type RoutingRule, type RoutingTarget } from './alert-routing'
import { attachToRules, type RuleLinkResult } from './routing-writes'

export function toRoutingRule(rule: AlertRule): RoutingRule {
  return { id: rule.id, name: rule.name, severity: rule.severity, enabled: rule.enabled, targetIds: rule.targetIds }
}

export function toRoutingTarget(target: NotificationTarget): RoutingTarget {
  return { id: target.id, name: target.name, targetType: target.targetType, minSeverity: target.minSeverity, enabled: target.enabled }
}

export function toRoutingEvent(event: AlertEvent): RoutingEvent {
  return {
    alertRuleId: event.alertRuleId,
    alertRuleName: event.alertRuleName,
    severity: event.severity,
    firedAt: event.firedAt ? timestampDate(event.firedAt) : undefined,
  }
}

/**
 * Rules, destinations and the latest events for the page. Mount only where
 * alerts are on the plan: the hooks ask the server as soon as they mount.
 */
export function useAlertRoutingData() {
  const rules = useAlertRulesQuiet(true)
  const targets = useNotificationTargets()
  const events = useAlertEvents()
  const routing = useMemo(
    () =>
      rules.data && targets.data
        ? computeRouting(rules.data.map(toRoutingRule), targets.data.map(toRoutingTarget), (events.data ?? []).map(toRoutingEvent))
        : undefined,
    [rules.data, targets.data, events.data],
  )
  const error = rules.error ?? targets.error
  return {
    rules,
    targets,
    events,
    routing,
    loading: rules.isLoading || targets.isLoading,
    error,
    /** The server refused because alerts are not on the plan: the plan, not a failure. */
    offPlan: !!error && isFeatureGateError(error),
    retry: () => {
      void rules.refetch()
      void targets.refetch()
    },
  }
}

/**
 * Links a destination to rules through UpdateAlertRule, never dropping a
 * rule's other destinations (see routing-writes.ts).
 */
export function useRuleLinker() {
  const orgId = useOrganizationId()
  const qc = useQueryClient()
  return useCallback(
    async (ruleIds: readonly string[], targetId: string, shownFor?: (ruleId: string) => readonly string[] | undefined): Promise<RuleLinkResult[]> => {
      const io = {
        read: async (id: string) => {
          const res = await getAlertRule({ id, tenantId: orgId })
          if (!res.rule) throw new Error('The rule no longer exists.')
          return res.rule.targetIds
        },
        write: async (id: string, targetIds: string[]) => {
          const res = await updateAlertRule({ id, tenantId: orgId, targetIds })
          return res.rule?.targetIds ?? []
        },
      }
      try {
        return await attachToRules(ruleIds, targetId, io, shownFor)
      } finally {
        await qc.invalidateQueries({ queryKey: ['alert-rules'] })
        void qc.invalidateQueries({ queryKey: ['alerts-summary'] })
      }
    },
    [orgId, qc],
  )
}
