import { ListError } from '@/components/layout/shell/list-error'
/**
 * The sandbox list: one row per sandbox with its state, name, size, image,
 * when it stops and the cost of its current or last run. Rows change as the
 * sandboxes do; the sentence underneath counts them and filters by group.
 */
import { useMemo, type ReactNode } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { Bot, Search as SearchIcon } from 'lucide-react'
import { Button } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { phaseIsStopped } from './lifecycle'
import { useAgents } from '@/hooks/deployments/use-agents'
import {
  useSandboxInstances,
  useSandboxLifecycleLive,
  useSandboxMachines,
  useSandboxOverview,
  useSandboxTemplates,
} from '@/hooks/deployments/use-sandbox'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import type { SandboxInstance } from '@/server/sandbox'
import {
  errorSentence,
  imageWords,
  listCounts,
  listRows,
  phaseIsBusy,
  phaseLabel,
  phaseTone,
  sandboxPhase,
  sandboxRunCost,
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
import { StateWord } from './status-line'
import { continuityFacts } from './continuity'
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

  if (isLoading) {
    return (
      <div className="flex min-h-0 flex-1 flex-col">
        <SkelRows count={5} label="Loading sandboxes" lead="dot" lines={1} meta trail="button" flush className="es-rule-b" />
      </div>
    )
  }

  if (error && !data) {
    return (
      <ListError title="Couldn't load sandboxes" error={error} onRetry={refetch} retrying={isFetching} />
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
      mobilePrimary: true,
      header: 'Name',
      sizing: 'fluid',
      minWidth: 200,
      render: (inst) => {
        const phase = sandboxPhase(inst)
        const quiet = phaseIsStopped(phase) || phase === 'archived' || phase === 'deleted'
        return (
          // Desktop rows stay one line. A stacked record can give the
          // name, short code and agent chip separate lines.
          <div className="flex min-w-0 items-center gap-2.5 group-data-[slot=table-record]/record:flex-wrap group-data-[slot=table-record]/record:gap-y-1">
            <Link
              to="/deployments/sandboxes/$sandboxId"
              params={{ sandboxId: inst.id }}
              onClick={(event) => event.stopPropagation()}
              className={cn(
                'truncate rounded-sm font-mono text-sm font-medium group-data-[slot=table-record]/record:whitespace-normal group-data-[slot=table-record]/record:wrap-anywhere outline-none focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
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
              <span {...replayMask} className="min-w-0 truncate text-sm text-danger group-data-[slot=table-record]/record:whitespace-normal group-data-[slot=table-record]/record:wrap-anywhere">
                {continuityFacts(inst, false).alert || errorSentence(inst.errorReason)}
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
            header: 'Compute cost',
            width: 165,
            minWidth: 150,
            render: (inst: SandboxInstance) => {
              const cost = sandboxRunCost(inst)
              if (!cost) return <span className="text-brand-main-400">Unavailable</span>
              return (
                <span className="inline-flex flex-wrap items-baseline gap-x-1.5 tabular-nums text-brand-main-200">
                  <span>{cost.value}</span>
                  <span className="text-xs text-brand-main-400">{cost.label}</span>
                </span>
              )
            },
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
      <div className="min-h-0 flex-1 overflow-auto">
        {rows.length === 0 ? (
          <ListEmpty
            icon={SearchIcon}
            title="No sandbox matches"
            action={
              <Button
                variant="outline"
                onClick={() => {
                  onShow(undefined)
                  onClearQuery()
                }}
              >
                Show all sandboxes
              </Button>
            }
          >
            {query.trim()
              ? 'Nothing here has those words in its name, short code, image or size.'
              : 'None are in that group right now.'}
          </ListEmpty>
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
