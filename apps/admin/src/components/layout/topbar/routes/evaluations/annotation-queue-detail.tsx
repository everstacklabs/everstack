import { type ActionGroup } from '@/components/layout/topbar/types'

// The queue page draws its own row (back to Annotation queues, the queue's
// name, Populate and Start annotating), and the annotate page its own: see
// routes/evaluations/annotation-queues_.$queueId.tsx and
// annotation-queues_.$queueId_.annotate.tsx. The populate sheet lives in
// components/evaluations/populate-queue-sheet.tsx.
export const EvaluationsAnnotationQueuesDetailActions: ActionGroup[] = []
