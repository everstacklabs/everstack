import { FeatureKey, type FeatureKeyType } from '@/config/features'

// The gateway explicitly advertises the evaluation and prompt services in
// editions with metered access. Keep all other CE gates unchanged. Older
// gateways that omit either feature still show the upgrade screen.
export function isEvaluationFeature(key: FeatureKeyType) {
  return key === FeatureKey.EVALUATIONS || key === FeatureKey.PROMPT_MANAGEMENT
}

export function featureBlocked(
  key: FeatureKeyType,
  enabled: boolean,
  isCE: boolean,
  isDev: boolean,
) {
  if (isDev) return false
  return !enabled || (isCE && !isEvaluationFeature(key))
}
