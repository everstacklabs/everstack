import { useState } from 'react'
import { Link } from '@tanstack/react-router'
import { GitCompare } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import { RelativeTime } from '@everstack/admin-core'
import { PageViews } from '@/components/layout/shell/page-views'
import { useWorkbenchHistory } from '@/hooks/evaluations/use-evals'
import { replayMask } from '@/lib/replay-privacy'
import { runName } from '../comparison'
import { previousSelection } from './draft'
import { evaluationSheetContentClass } from '../evaluation-form'

export function OpenWorkbench({ disabled }: { disabled: boolean }) {
  const [open, setOpen] = useState(false)
  return (
    <ui.Sheet open={open} onOpenChange={setOpen}>
      <ui.SheetTrigger asChild>
        <Button disabled={disabled} variant="transparent" size="sm">
          <GitCompare className="size-3.5" />
          Improve a run
        </Button>
      </ui.SheetTrigger>
      <ui.SheetContent
        side="right"
        className={`${evaluationSheetContentClass} sm:max-w-lg`}
        {...replayMask}
      >
        <ui.SheetHeader>
          <ui.SheetTitle>Improve a run</ui.SheetTitle>
          <ui.SheetDescription className="sr-only">
            Test changes against the same examples, or reopen a draft.
          </ui.SheetDescription>
        </ui.SheetHeader>
        <ui.SheetBody className="px-0">
          {open && <RunList close={() => setOpen(false)} />}
        </ui.SheetBody>
      </ui.SheetContent>
    </ui.Sheet>
  )
}

function RunList({ close }: { close: () => void }) {
  const [view, setView] = useState<'drafts' | 'completed'>('completed')
  const history = useWorkbenchHistory(view)
  const runs = history.data?.pages.flatMap((page) => page.evalRuns) ?? []
  return (
    <>
      <div className="border-b border-[var(--es-edge)] px-3 py-2">
        <PageViews
          label="Playground runs"
          value={view}
          onChange={setView}
          tabs={[
            { key: 'completed', label: 'Completed runs' },
            { key: 'drafts', label: 'Draft runs' },
          ]}
        />
      </div>
      <div className="text-[13px] text-brand-main-100">
        {history.isPending ? (
          <p role="status" className="p-4">
            Loading runs…
          </p>
        ) : history.isError ? (
          <p role="alert" className="p-4">
            Couldn’t load runs.{' '}
            <button
              className="underline"
              onClick={() => void history.refetch()}
            >
              Retry
            </button>
          </p>
        ) : !runs.length ? (
          <div className="space-y-2 p-4">
            <p>
              {view === 'drafts'
                ? 'After you run a draft, you can return to it here.'
                : 'Run an evaluation to capture the examples and answers to compare.'}
            </p>
            {view === 'drafts' ? (
              <button
                type="button"
                className="underline"
                onClick={() => setView('completed')}
              >
                Choose a completed run
              </button>
            ) : (
              <Link
                to="/evaluations"
                search={{ view: 'saved' }}
                onClick={close}
                className="underline"
              >
                Open evaluations
              </Link>
            )}
          </div>
        ) : (
          runs.map((r) => {
            const draft = view === 'drafts' && previousSelection(r)
            const allowed = r.evalTargetType === 'model' && r.completedItems > 0
            const content = (
              <>
                <span className="flex min-w-0 items-center gap-2">
                  <span className="truncate font-medium text-brand-main-50">
                    {runName(r)} · {r.name || r.evalTargetId}
                  </span>
                  <span className="ml-auto shrink-0 text-xs text-brand-main-300">
                    <RelativeTime value={r.createdAt} />
                  </span>
                </span>
                <span className="block truncate text-xs text-brand-main-300">
                  {r.evalTargetId} · {r.completedItems} of {r.totalItems}{' '}
                  answers{draft ? ` · ${r.status}` : ''}
                  {!draft && !allowed ? ' · View results' : ''}
                </span>
              </>
            )
            const cls =
              'block space-y-1 border-b border-[var(--es-edge)] px-4 py-3 hover:bg-[var(--es-hover)] focus-visible:bg-[var(--es-hover)]'
            return draft || allowed ? (
              <Link
                key={r.id}
                className={cls}
                to="/evaluations/playground"
                search={draft ? { draft: r.id } : { candidate: r.id }}
                onClick={close}
              >
                {content}
              </Link>
            ) : (
              <Link
                key={r.id}
                className={cls}
                to="/evaluations/runs/$runId"
                params={{ runId: r.id }}
                onClick={close}
              >
                {content}
              </Link>
            )
          })
        )}
        {history.hasNextPage && (
          <button
            type="button"
            className="p-4 underline"
            onClick={() => void history.fetchNextPage()}
            disabled={history.isFetchingNextPage}
          >
            Show more
          </button>
        )}
      </div>
    </>
  )
}
