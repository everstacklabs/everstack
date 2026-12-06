import { type ActionGroup } from '@/components/layout/topbar/types'

// The page draws its own row (type views, search, New score config): see
// routes/evaluations/score-configs.tsx.
export const EvaluationsScoreConfigsActions: ActionGroup[] = [
  {
    title: 'Score Configs',
  },
]

// The page draws its own row (back link and title): see
// routes/evaluations/score-configs_.new.tsx.
export const EvaluationsScoreConfigsNewActions: ActionGroup[] = []
