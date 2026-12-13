import { type ReactNode, useState } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { Button, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { Plus } from 'lucide-react'
import { usePermissions } from '@/hooks/auth'
import {
  useAnnotationQueues,
  usePopulateFromSource,
  type QualitySelection,
} from '@/hooks/evaluations/use-annotations'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { QueueStatus } from '@/server/annotations'
import { replayMask } from '@/lib/replay-privacy'

// Select by IDs on the server. Opening a menu never claims work, and adding
// to an existing queue skips previous reviews, including corrections.
export function SendForReview({
  selection,
  children,
  outline = false,
}: {
  selection: QualitySelection
  children: ReactNode
  outline?: boolean
}) {
  const { can } = usePermissions()
  const [open, setOpen] = useState(false)
  const query = useAnnotationQueues(open)
  const send = usePopulateFromSource()
  const navigate = useNavigate()
  const scorerId = selection.scorerId ?? ''
  const queues =
    query.data
      ?.filter((q) => q.status === QueueStatus.ACTIVE)
      .sort(
        (a, b) =>
          Number(b.scoreConfigIds.includes(scorerId)) -
          Number(a.scoreConfigIds.includes(scorerId)),
      ) ?? []
  const search =
    'comparisonId' in selection
      ? { comparison: selection.comparisonId, scorer: selection.scorerId }
      : {
          rule: selection.trafficRuleId,
          scorer: selection.scorerId,
          days: selection.days,
        }
  const add = (queueId: string) =>
    send.mutate(
      { queueId, maxItems: 1000, ...selection },
      {
        onError: (err) => toast.error(err.message),
        onSuccess: (result) => {
          if (result.addedCount)
            toast.success(
              `Added ${result.addedCount} ${result.addedCount === 1 ? 'response' : 'responses'} to review`,
            )
          else toast.info('No new responses to add.')
          setOpen(false)
          void navigate({
            to: '/evaluations/annotation-queues/$queueId',
            params: { queueId },
          })
        },
      },
    )
  return (
    <ui.Popover open={open} onOpenChange={setOpen}>
      <ui.PopoverTrigger asChild>
        <Button
          variant={outline ? 'outline' : 'default'}
          className="h-7 px-2.5 text-xs"
          size="sm"
        >
          {children}
        </Button>
      </ui.PopoverTrigger>
      <ui.PopoverContent
        align="start"
        className="es-floating w-[min(310px,90vw)] p-2 text-[13px]"
        {...replayMask}
      >
        <h3 className="px-2 pt-1 font-medium text-brand-main-50">
          Send to review
        </h3>
        <p className="px-2 py-1 text-xs leading-5 text-brand-main-300">
          {'comparisonId' in selection
            ? 'All responses that got worse on this measure.'
            : 'Flagged answers from this rule in the selected period.'}{' '}
          Up to 1,000 new answers per batch.
        </p>
        <div className="max-h-64 overflow-auto scrollbar-macos">
          {query.isPending ? (
            <p className="p-2">Loading queues…</p>
          ) : query.isError ? (
            <button
              type="button"
              onClick={() => void query.refetch()}
              className={QUIET_BUTTON}
            >
              Retry loading queues
            </button>
          ) : (
            queues.map((q) => (
              <button
                type="button"
                key={q.id}
                onClick={() => add(q.id)}
                disabled={send.isPending}
                className={cn(QUIET_BUTTON, 'w-full justify-between')}
              >
                <span className="truncate">{q.name}</span>
                {q.scoreConfigIds.includes(scorerId) && (
                  <span className="shrink-0 text-xs text-brand-main-300">
                    Same measure
                  </span>
                )}
              </button>
            ))
          )}
        </div>
        {can('resource:create') ? (
          <Link
            className={QUIET_BUTTON}
            to="/evaluations/annotation-queues/new"
            search={search}
          >
            <Plus />
            New queue
          </Link>
        ) : (
          !queues.length && <p className="p-2">No active queues</p>
        )}
      </ui.PopoverContent>
    </ui.Popover>
  )
}
