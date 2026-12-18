import type { ModelTrial } from '@/lib/model-trial'

export const MODEL_TRIAL_QUERY_KEY = ['billing', 'model-trial'] as const

// A self-hosted gateway uses the providers configured by its operator.
export function useModelTrial(): { data: ModelTrial | null; isLoading: boolean } {
  return { data: null, isLoading: false }
}
