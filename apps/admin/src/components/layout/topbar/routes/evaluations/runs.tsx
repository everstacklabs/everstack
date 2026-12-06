import { type ActionGroup } from '@/components/layout/topbar/types'

// The page draws its own row (status views, search, Filter, Compare, New run): see routes/evaluations/runs.tsx.
export const EvaluationsRunsActions: ActionGroup[] = [
  {
    title: 'Eval Runs',
  },
]

export const EvaluationsRunsNewActions: ActionGroup[] = [
  {
    title: 'New Eval Run',
    actions: [],
  },
]
