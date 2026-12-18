import { useState } from 'react'
import { toast } from '@everstack/ui/components'
import { useSession } from '@/hooks/auth'
import { useSubmitAnnotation } from './use-annotations'
import { QueueItemStatus, type AnnotationQueueItem } from '@/server/annotations'
import type { ScoreConfig } from '@/server/datasets'
import {
  gradeEntry,
  previousGrades,
  type GradeBook,
  type GradeDraft,
} from '@/components/evaluations/review'

// Both Review and Playground edit a real queue item. Key the form by item ID
// and revision so a correction never reuses grades from an older response.
export function useReviewEditor(
  item: AnnotationQueueItem,
  configs: ScoreConfig[],
  editable: boolean,
) {
  const { data: session } = useSession()
  const submit = useSubmitAnnotation()
  const [draft, setDraft] = useState<GradeBook>(() => previousGrades(item))
  const entries = configs.flatMap((c) => gradeEntry(c, draft[c.id]) ?? [])
  const correction = item.status === QueueItemStatus.COMPLETED
  const canGrade =
    editable &&
    (!item.assignedTo || item.assignedTo === session?.user?.user?.id)
  const complete =
    canGrade &&
    !submit.isPending &&
    entries.length === configs.length &&
    configs.length > 0
  function update(id: string, change: GradeDraft) {
    setDraft((d) => ({ ...d, [id]: { ...d[id], ...change } }))
  }
  async function save(after?: () => void) {
    if (!complete) return
    // Refresh can replace this editor with the next item or revision. Local
    // mutation callbacks would then be detached before closing the panel.
    try {
      await submit.mutateAsync({
        itemId: item.id,
        scores: entries,
        expectedRevision: item.reviewRevision,
      })
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not save review')
      return
    }
    toast.success(correction ? 'Review updated' : 'Review saved')
    after?.()
  }
  return {
    submit,
    draft,
    entries,
    correction,
    canGrade,
    complete,
    update,
    save,
  }
}
