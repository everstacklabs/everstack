import { type ActionGroup } from '@/components/layout/topbar/types'

// The page draws its own row (type views, search, New score config): see
// routes/evaluations/score-configs.tsx.
export const EvaluationsScoreConfigsActions: ActionGroup[] = [
  {
    title: 'Score Configs',
  },
]

export const EvaluationsScoreConfigsNewActions: ActionGroup[] = [
  {
    title: 'New Score Config',
    actions: [],
  },
]
