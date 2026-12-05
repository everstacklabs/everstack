/**
 * The sandbox list: one row per sandbox with its state, name, size, image,
 * when it stops and what it has cost since it started. Rows change as the
 * sandboxes do; the sentence underneath counts them and filters by group.
 */
import { useMemo, type ReactNode } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { Bot, SearchX, TriangleAlert } from 'lucide-react'
import { Button } from '@everstack/ui/components'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { useAgents } from '@/hooks/deployments/use-agents'
import {
  useSandboxInstances,
  useSandboxLifecycleLive,
  useSandboxMachines,
  useSandboxOverview,
  useSandboxTemplates,
} from '@/hooks/deployments/use-sandbox'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { cleanErrorMessage } from '@/lib/feature-gate-error'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import type { SandboxInstance } from '@/server/sandbox'
import { CenterState } from './console-state'
import {
  costWords,
  errorSentence,
  imageWords,
  listBucket,
  listCounts,
  listRows,
  phaseIsBusy,
  phaseLabel,
  phaseTone,
  sandboxPhase,
  sandboxSpec,
  sandboxTitle,
  sizeName,
  sortNewestFirst,
  specWords,
  stopsWords,
  type ListBucket,
} from './sandbox-model'
import { SandboxQuestions, SandboxRowActions, useSandboxQuestion } from './sandbox-row-menu'
import { SandboxesFooter } from './sandboxes-footer'
import { PHRASE, StateWord } from './status-line'
import { useSandboxBilled } from './use-sandbox-billed'

/** The agent that keeps a sandbox, by name, as a way to it. */
function AgentChip({ agentId }: { agentId: string }) {
  const { data: agents } = useAgents()
  const name = agents?.find((agent) => agent.id === agentId)?.name
  return (
    <Link
      to="/deployments/agents/$agentId"
      params={{ agentId }}
      onClick={(event) => event.stopPropagation()}
      className="inline-flex h-5 max-w-40 shrink-0 items-center gap-1 rounded-full border border-[var(--es-edge-strong)] bg-[var(--es-control-bg)] px-1.5 text-xs text-brand-main-200 outline-none transition-colors hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
    >
      <Bot aria-hidden className="size-3 shrink-0 text-brand-main-400" />
      <span className="truncate" {...replayMask}>{name ?? 'agent'}</span>
    </Link>
  )
}

/** Rows shaped like the real ones, shown while the first answer is on its way. */
function ListSkeleton() {
  return (
    <div aria-busy className="flex min-h-0 flex-1 flex-col" role="status" aria-label="Loading sandboxes">
      {[36, 44, 28, 40, 32].map((width, index) => (
        <div key={index} className="flex h-11 items-center gap-6 border-b border-[var(--es-edge)] px-4">
          <span className="h-2.5 w-16 rounded-full bg-[var(--es-hover)]" />
          <span className="h-2.5 rounded-full bg-[var(--es-hover)]" style={{ width: `${width * 4}px` }} />
          <span className="ml-auto h-2.5 w-24 rounded-full bg-[var(--es-hover)]" />
          <span className="h-2.5 w-20 rounded-full bg-[var(--es-hover)]" />
        </div>
      ))}
    </div>
  )
}

export function SandboxesList({
  query,
  show,
  onShow,
  onClearQuery,
  empty,
}: {
  /** The search box's words. */
  query: string
  /** The group a footer count narrowed the list to. */
  show: ListBucket | undefined
  onShow: (bucket: ListBucket | undefined) => void
  onClearQuery: () => void
  /** What to show when there are no sandboxes at all. */
  empty: ReactNode
}) {
  const navigate = useNavigate()
  const { data, isLoading, error, refetch, isFetching } = useSandboxInstances()
  const { data: templates } = useSandboxTemplates()
  const { data: machines } = useSandboxMachines()
  const { data: overview } = useSandboxOverview()
  const live = useSandboxLifecycleLive()
  const billed = useSandboxBilled()
  const { can } = usePermissions()
  const canCreate = can('resource:create')
  const { question, ask, close } = useSandboxQuestion()

  const all = useMemo(() => sortNewestFirst(data?.instances ?? []), [data?.instances])
  const counts = useMemo(() => listCounts(all), [all])
  const sizes = machines?.sizes ?? []
  const rows = useMemo(
    () =>
      listRows(all, {
        show,
        query,
        // Search what the row says, not the raw image reference behind it.
        words: (inst) => `${imageWords(inst.image, templates ?? []).name} ${sizeName(sandboxSpec(inst), sizes) ?? ''}`,
      }),
    [all, show, query, templates, sizes],
  )

  if (isLoading) return <ListSkeleton />

  if (error && !data) {
    return (
      <CenterState
        icon={<TriangleAlert aria-hidden className="size-6" />}
        tone="bad"
        title="The sandbox list did not load"
        actions={
          <Button size="sm" variant="outline" disabled={isFetching} onClick={() => void refetch()}>
            Try again
          </Button>
        }
      >
        {cleanErrorMessage(error) || 'Something went wrong on the way.'}
      </CenterState>
    )
  }

  // Nothing here yet, and nothing hidden behind a filter either.
  if (counts.total === 0 && !show) {
    return (
      <>
        {empty}
        {counts.deleted > 0 && (
          <SandboxesFooter counts={counts} shown={0} show={show} onShow={onShow} searching={false} overview={overview} planWords="" live={live} />
        )}
      </>
    )
  }

  const columns: ColumnConfig<SandboxInstance>[] = [
    {
      id: 'state',
      header: 'State',
      width: 120,
      minWidth: 104,
      render: (inst) => {
        const phase = sandboxPhase(inst)
        return (
          <StateWord tone={phaseTone(phase)} busy={phaseIsBusy(phase)} className="text-sm">
            {phaseLabel(phase)}
          </StateWord>
        )
      },
    },
    {
      id: 'name',
      header: 'Name',
      sizing: 'fluid',
      minWidth: 200,
      render: (inst) => {
        const phase = sandboxPhase(inst)
        const quiet = listBucket(phase) === 'stopped' || phase === 'deleted'
        return (
          // One line in every state, so every row is the same height. An
          // error's sentence sits after the name and truncates with it.
          <div className="flex min-w-0 items-center gap-2.5">
            <Link
              to="/deployments/sandboxes/$sandboxId"
              params={{ sandboxId: inst.id }}
              onClick={(event) => event.stopPropagation()}
              className={cn(
                'truncate rounded-sm font-mono text-sm font-medium outline-none focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
                quiet ? 'text-brand-main-300' : 'text-brand-main-50',
              )}
              {...replayMask}
            >
              {sandboxTitle(inst)}
            </Link>
            {inst.name && inst.shortCode && (
              <span className="shrink-0 font-mono text-xs text-brand-main-450" {...replayMask}>{inst.shortCode}</span>
            )}
            {inst.agentId && <AgentChip agentId={inst.agentId} />}
            {phase === 'error' && (
              <span title={errorSentence(inst.errorReason)} className="min-w-0 truncate text-sm text-danger">
                {errorSentence(inst.errorReason)}
              </span>
            )}
          </div>
        )
      },
    },
    {
      id: 'size',
      header: 'Size',
      width: 170,
      minWidth: 150,
      render: (inst) => {
        const spec = sandboxSpec(inst)
        const name = sizeName(spec, sizes)
        const words = specWords(spec)
        if (!name) return <span className="text-brand-main-200">{words}</span>
        return (
          <span className="text-brand-main-200">
            {name}
            {words && <span className="ml-1.5 text-brand-main-450">{words}</span>}
          </span>
        )
      },
    },
    {
      id: 'image',
      header: 'Image',
      width: 170,
      minWidth: 150,
      render: (inst) => <span className="truncate text-brand-main-200">{imageWords(inst.image, templates ?? []).name}</span>,
    },
    {
      id: 'stops',
      header: 'Stops',
      width: 170,
      minWidth: 150,
      render: (inst) => {
        const stops = stopsWords(inst)
        return (
          <span title={stops.title || undefined} className={stops.quiet ? 'text-brand-main-400' : 'text-brand-main-200'}>
            {stops.text}
          </span>
        )
      },
    },
    ...(billed
      ? [
          {
            id: 'cost',
            header: 'Cost since start',
            width: 130,
            minWidth: 110,
            align: 'right' as const,
            render: (inst: SandboxInstance) => (
              <span className="tabular-nums text-brand-main-200">
                {sandboxPhase(inst) === 'started' ? costWords(inst.currentComputeCostUsd) : ''}
              </span>
            ),
          },
        ]
      : []),
    {
      id: 'actions',
      header: '',
      width: 132,
      minWidth: 132,
      maxWidth: 132,
      resizable: false,
      render: (inst) => <SandboxRowActions instance={inst} canCreate={canCreate} onAsk={ask} />,
    },
  ]

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="min-h-0 flex-1 overflow-hidden">
        {rows.length === 0 ? (
          <CenterState icon={<SearchX aria-hidden className="size-6" />} title="No sandbox matches">
            {query.trim() ? 'Nothing here has those words in its name, short code, image or size. ' : 'None are in that group right now. '}
            <button
              type="button"
              className={PHRASE}
              onClick={() => {
                onShow(undefined)
                onClearQuery()
              }}
            >
              Show all sandboxes
            </button>
          </CenterState>
        ) : (
          <ResponsiveTable
            tableId="deployments.sandboxes"
            columns={columns}
            data={rows}
            rowKey={(inst) => inst.id}
            onRowClick={(inst) => void navigate({ to: '/deployments/sandboxes/$sandboxId', params: { sandboxId: inst.id } })}
            // min-h-11: a busy row (starting, stopping) has no action button, so
            // without a floor it sits shorter than its neighbours.
            rowClassName="group min-h-11 cursor-pointer transition-colors hover:bg-[var(--es-hover)]"
            minTableWidth="100%"
            forceLeftAlign
          />
        )}
      </div>
      <SandboxesFooter
        counts={counts}
        shown={rows.length}
        show={show}
        onShow={onShow}
        searching={query.trim() !== ''}
        overview={overview}
        planWords={billed ? 'on this plan' : ''}
        live={live}
      />
      <SandboxQuestions question={question} onClose={close} />
    </div>
  )
}
