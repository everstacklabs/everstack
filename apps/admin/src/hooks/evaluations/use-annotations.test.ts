import { expect, it } from 'vitest'
import { create } from '@everstack/client'
import {
  AnnotationQueueSchema,
  QueueStatus,
} from '@everstack/proto/everstack/annotations/v1/annotations_pb'
import { activeReviewQueues } from './use-annotations'

it('suggests active queues for the selected measure without reordering the saved list', () => {
  const queue = (
    id: string,
    scoreConfigIds: string[],
    status = QueueStatus.ACTIVE,
  ) => create(AnnotationQueueSchema, { id, scoreConfigIds, status })
  const tone = queue('voice', ['tone'])
  const paused = queue('old', ['accuracy'], QueueStatus.PAUSED)
  const both = queue('policy', ['tone', 'accuracy'])
  const accuracy = queue('facts', ['accuracy'])
  const queues = [tone, paused, both, accuracy]

  expect(activeReviewQueues(queues, 'accuracy')).toEqual([both, accuracy, tone])
  expect(activeReviewQueues(queues, 'tone')).toEqual([tone, both, accuracy])
  expect(activeReviewQueues(queues)).toEqual([tone, both, accuracy])
  expect(queues).toEqual([tone, paused, both, accuracy])
})
