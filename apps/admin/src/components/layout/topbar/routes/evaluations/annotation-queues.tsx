import { type ActionGroup } from '@/components/layout/topbar/types'

// The page draws its own row (views, search, New queue): see
// routes/evaluations/annotation-queues.tsx.
export const EvaluationsAnnotationQueuesActions: ActionGroup[] = [
  {
    title: 'Annotation Queues',
  },
]

// The page draws its own row (back link and title): see
// routes/evaluations/annotation-queues_.new.tsx.
export const EvaluationsAnnotationQueuesNewActions: ActionGroup[] = []
