import { type ActionGroup } from '@/components/layout/topbar/types'

// The page draws its one action (New run) at the end of the product tabs:
// see routes/evaluations/index.tsx.
export const EvaluationsHomeActions: ActionGroup[] = [
  {
    title: 'Evaluations',
  },
]
