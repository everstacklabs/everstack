import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import { FlaskConical } from 'lucide-react'
import { newDraft, taskConfig } from '@/components/evaluations/definition'
import { useCreateEvalRun } from '@/hooks/evaluations/use-evals'
import { usePermissions } from '@/hooks/auth'
import { getActiveOrgId } from '@/lib/active-org'
import { datasetTask, isTaskRunnable } from '@/stores/playground-run-store'
import {
  newId,
  usePlaygroundStore,
  type PlaygroundVariant,
} from '@/stores/playground-store'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'

export function ExperimentsButton({
  allowBatch = false,
  tasks,
}: {
  allowBatch?: boolean
  tasks?: PlaygroundVariant[]
}) {
  const { can } = usePermissions()
  const client = useQueryClient()
  const navigate = useNavigate()
  const create = useCreateEvalRun()
  const { variants, datasetId, scorerConfigIds, playgroundName } =
    usePlaygroundStore()
  const [busy, setBusy] = useState(false)
  const [open, setOpen] = useState(false)
  const candidates = (tasks ?? variants).flatMap((v, i) => {
    if (v.type !== 'prompt' || !isTaskRunnable(v)) return []
    const prepared = datasetTask(v)
    if (prepared.templating === 'none') return []
    return [
      { v, config: taskConfig(prepared), letter: String.fromCharCode(65 + i) },
    ]
  })
  if (!can('resource:create') || !candidates.length) return null
  function stage({ v, config, letter }: (typeof candidates)[number]) {
    const task = newId()
    client.setQueryData(['eval-draft', getActiveOrgId(), task], {
      ...newDraft({ dataset: datasetId }),
      name: playgroundName ? `${playgroundName} · ${letter}` : '',
      evalTargetId: v.model,
      evalConfig: config,
      scorerConfigIds,
    })
    setOpen(false)
    void navigate({ to: '/evaluations/new', search: { task } })
  }
  async function batch() {
    if (!datasetId || !candidates.length || busy) return
    setBusy(true)
    try {
      const results = await Promise.allSettled(
        candidates.map(({ v, config, letter }) =>
          create.mutateAsync({
            name: `${playgroundName?.trim() || 'Playground'} · ${letter}`,
            datasetId,
            evalTargetType: 'model',
            evalTargetId: v.model,
            evalConfig: config,
            scorerConfigIds,
          }),
        ),
      )
      const ids = results.flatMap((r) =>
        r.status === 'fulfilled' && r.value.evalRun ? [r.value.evalRun.id] : [],
      )
      const failure = results.find((r) => r.status === 'rejected')
      if (failure?.status === 'rejected')
        toast.error(
          failure.reason instanceof Error
            ? failure.reason.message
            : 'A run could not be started.',
        )
      if (!ids.length) return
      setOpen(false)
      toast.success(`Started ${ids.length} of ${candidates.length} runs`)
      if (ids.length === 2)
        void navigate({
          to: '/evaluations/runs/compare',
          search: { runs: ids.join(',') },
        })
      else if (ids.length === 1)
        void navigate({
          to: '/evaluations/runs/$runId',
          params: { runId: ids[0] },
        })
      else void navigate({ to: '/evaluations/runs' })
    } finally {
      setBusy(false)
    }
  }
  return (
    <ui.Popover open={open} onOpenChange={setOpen}>
      <ui.PopoverTrigger asChild>
        <button type="button" className={QUIET_BUTTON}>
          <FlaskConical />
          Evaluate
        </button>
      </ui.PopoverTrigger>
      <ui.PopoverContent
        align="end"
        className="es-floating w-[min(22rem,90vw)] space-y-3 p-3 text-[13px] text-brand-main-100"
      >
        <p className="font-medium text-brand-main-50">Save an evaluation</p>
        <p className="text-xs leading-5 text-brand-main-300">
          Choose a prompt to reuse its messages, model settings and scorers.
          Check the setup before running it.
        </p>
        {candidates.map((c) => (
          <button
            type="button"
            key={c.v.id}
            className="flex w-full items-center gap-2 rounded-md px-2 py-2 text-left hover:bg-[var(--es-hover)]"
            onClick={() => stage(c)}
          >
            <span className="text-brand-main-400">{c.letter}</span>
            <span className="truncate">{c.v.model}</span>
            <span className="ml-auto shrink-0 text-xs">Set up</span>
          </button>
        ))}
        {allowBatch && datasetId && (
          <div className="space-y-2 border-t border-[var(--es-edge)] pt-3">
            <p className="text-xs text-brand-main-300">
              One-time runs use every saved example. Local edits and workflow
              tasks stay here.
            </p>
            <Button
              size="sm"
              variant="outline"
              onClick={() => void batch()}
              disabled={busy}
            >
              {busy
                ? 'Starting…'
                : `Run ${candidates.length} prompt${candidates.length === 1 ? '' : 's'} on full dataset`}
            </Button>
          </div>
        )}
      </ui.PopoverContent>
    </ui.Popover>
  )
}
