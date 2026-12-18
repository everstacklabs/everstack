import { useState } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import {
  Copy,
  Download,
  Flag,
  GitCompare,
  RotateCcw,
  Square,
  FlaskConical,
} from 'lucide-react'
import { toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { usePermissions } from '@/hooks/auth'
import {
  useCancelEvalRun,
  useRetryEvalRun,
  useSetBaseline,
} from '@/hooks/evaluations/use-evals'
import {
  getReadableUploadErrorMessage,
  useFileUpload,
} from '@/hooks/storage/use-file-upload'
import { getEvalRunItems, type EvalRun } from '@/server/evals'
import { ObjectPurpose } from '@/server/storage'
import { CompareRunsButton } from './eval-run-select-sheet'
import {
  OverflowMenu,
  QUIET_BUTTON,
  type OverflowAction,
} from '@/components/layout/shell/toolbar-controls'
import { exportItems, resultsCsv } from './results'

export function RunActions({
  run,
  baseline,
}: {
  run: EvalRun
  baseline?: string
}) {
  const { can } = usePermissions()
  const canEdit = can('resource:edit')
  const navigate = useNavigate()
  const cancel = useCancelEvalRun()
  const retry = useRetryEvalRun()
  const pin = useSetBaseline()
  const { upload } = useFileUpload()
  const [confirm, setConfirm] = useState<'stop' | 'retry' | 'all'>()
  const [exporting, setExporting] = useState(false)
  const active = run.status === 'running' || run.status === 'pending'
  const resume =
    run.status === 'cancelled' || (run.status === 'failed' && !run.failedItems)
  const onError = (err: Error) => toast.error(err.message)

  async function download(format: 'csv' | 'json' | 'storage') {
    setExporting(true)
    try {
      const rows = await exportItems(run.id, getEvalRunItems)
      if (!rows.length) throw new Error('There are no results to export.')
      const csv = format === 'csv'
      const file = new File(
        [csv ? resultsCsv(rows) : JSON.stringify(rows, null, 2)],
        `eval-run-${run.id}.${csv ? 'csv' : 'json'}`,
        { type: csv ? 'text/csv' : 'application/json' },
      )
      if (format === 'storage') {
        await upload(file, ObjectPurpose.EVAL_RESULT, 'eval_run', run.id)
        toast.success('Results exported to storage')
      } else {
        const url = URL.createObjectURL(file)
        const a = document.createElement('a')
        a.href = url
        a.download = file.name
        document.body.appendChild(a)
        a.click()
        a.remove()
        setTimeout(() => URL.revokeObjectURL(url), 1000)
      }
    } catch (err) {
      toast.error(getReadableUploadErrorMessage(err))
    } finally {
      setExporting(false)
    }
  }
  const actions: OverflowAction[] = []
  if (can('resource:create'))
    actions.push({
      key: 'copy',
      label: 'Use as new eval',
      icon: <Copy />,
      onSelect: () =>
        void navigate({ to: '/evaluations/new', search: { fromRun: run.id } }),
    })
  if (!active && !run.isBaseline && canEdit && run.totalItems > 0) {
    if (!resume && run.failedItems > 0)
      actions.push({
        key: 'failed',
        label: 'Retry failed examples',
        icon: <RotateCcw />,
        disabled: retry.isPending,
        onSelect: () => setConfirm('retry'),
      })
    actions.push({
      key: 'all',
      label: 'Retry all examples',
      icon: <RotateCcw />,
      disabled: retry.isPending,
      onSelect: () => setConfirm('all'),
    })
  }
  for (const format of ['csv', 'json', 'storage'] as const) {
    if (format === 'storage' && !can('resource:create')) continue
    actions.push({
      key: format,
      label:
        format === 'storage'
          ? 'Export to storage'
          : `Download ${format.toUpperCase()}`,
      icon: <Download />,
      disabled: exporting || !run.totalItems || active,
      onSelect: () => void download(format),
    })
  }
  return (
    <>
      {run.trigger === 'playground' ? (
        <Link
          className={QUIET_BUTTON}
          to="/evaluations/playground"
          search={{ draft: run.id }}
        >
          <FlaskConical />
          Open draft
        </Link>
      ) : (
        run.status === 'completed' &&
        run.totalItems > 0 &&
        can('resource:create') && (
          <Link
            className={QUIET_BUTTON}
            to="/evaluations/playground"
            search={{
              candidate: run.id,
              against: baseline && baseline !== run.id ? baseline : undefined,
            }}
          >
            <FlaskConical />
            Playground
          </Link>
        )
      )}
      {canEdit &&
        run.status === 'completed' &&
        !run.isBaseline &&
        run.trigger !== 'playground' && (
          <button
            className={QUIET_BUTTON}
            type="button"
            disabled={pin.isPending}
            onClick={() =>
              pin.mutate(run.id, {
                onError,
                onSuccess: () => toast.success('Baseline set'),
              })
            }
          >
            <Flag />
            <span className="max-md:sr-only">Set as baseline</span>
          </button>
        )}
      {resume && canEdit && !run.isBaseline && (
        <button
          className={QUIET_BUTTON}
          type="button"
          disabled={retry.isPending}
          onClick={() =>
            retry.mutate({ id: run.id, retryAll: false }, { onError })
          }
        >
          <RotateCcw />
          {run.status === 'cancelled' ? 'Resume run' : 'Retry run'}
        </button>
      )}
      {!active &&
        !resume &&
        canEdit &&
        run.failedItems > 0 &&
        !run.isBaseline && (
          <button
            className={QUIET_BUTTON}
            type="button"
            disabled={retry.isPending}
            onClick={() => setConfirm('retry')}
          >
            <RotateCcw />
            Retry failed
          </button>
        )}
      {active && canEdit && (
        <button
          className={QUIET_BUTTON}
          type="button"
          disabled={cancel.isPending}
          onClick={() => setConfirm('stop')}
        >
          <Square />
          Stop
        </button>
      )}
      {run.status === 'completed' && baseline && baseline !== run.id ? (
        <Link
          className={QUIET_BUTTON}
          to="/evaluations/runs/compare"
          search={{ runs: `${baseline},${run.id}` }}
        >
          <GitCompare />
          Compare<span className="max-lg:hidden">to baseline</span>
        </Link>
      ) : (
        <CompareRunsButton appearance="quiet" initialRunIds={[run.id]} />
      )}
      <OverflowMenu actions={actions} />
      <ui.AlertDialog
        open={!!confirm}
        onOpenChange={(open) => {
          if (!open) setConfirm(undefined)
        }}
      >
        <ui.AlertDialogContent>
          <ui.AlertDialogTitle>
            {confirm === 'stop'
              ? 'Stop this run?'
              : confirm === 'retry'
                ? 'Retry failed examples?'
                : 'Retry all examples?'}
          </ui.AlertDialogTitle>
          <ui.AlertDialogDescription>
            {confirm === 'stop'
              ? 'Completed responses stay available. Remaining examples will stop processing.'
              : `This replaces ${confirm === 'all' ? 'all results for this run' : 'the failed results'} and may incur model costs. To keep the original results, start a new run.`}
          </ui.AlertDialogDescription>
          <ui.AlertDialogFooter>
            <ui.AlertDialogCancel>Cancel</ui.AlertDialogCancel>
            <ui.AlertDialogAction
              onClick={() =>
                confirm === 'stop'
                  ? cancel.mutate(run.id, { onError })
                  : retry.mutate(
                      { id: run.id, retryAll: confirm === 'all' },
                      { onError },
                    )
              }
            >
              {confirm === 'stop' ? 'Stop run' : 'Retry'}
            </ui.AlertDialogAction>
          </ui.AlertDialogFooter>
        </ui.AlertDialogContent>
      </ui.AlertDialog>
    </>
  )
}
