import { type ActionGroup } from '@/components/layout/topbar/types'

// The page draws its own row (views, search, New queue): see
// routes/evaluations/annotation-queues.tsx.
export const EvaluationsAnnotationQueuesActions: ActionGroup[] = [
  {
    title: 'Annotation Queues',
  },
]

export const EvaluationsAnnotationQueuesNewActions: ActionGroup[] = [
  {
    title: 'New Queue',
    actions: [],
  },
]
