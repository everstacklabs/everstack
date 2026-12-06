import { useEffect, useMemo, useRef, useState } from 'react'
import { useAgent } from '@/hooks/deployments/use-agents'
import { useWorkflows } from '@/hooks/deployments/use-workflows'
import { Link } from '@tanstack/react-router'
import {
  useAgentTriggers,
  useDeleteTrigger,
  useUpdateTrigger,
  useTestTrigger,
} from '@/hooks/deployments/use-agent-triggers'
import {
  useDeleteCron,
  useRunCronNow,
  useSandboxCrons,
  useSandboxTriggers,
  useUpdateCron,
} from '@/hooks/deployments/use-sandbox'
import { CreateTriggerDialog } from './create-trigger-dialog'
import { SandboxCronDetailSheet } from './sandbox-cron-detail-sheet'
import { TriggerDetailSheet } from './trigger-detail-sheet'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { PageViews } from '@/components/layout/shell/page-views'
import { PrimaryAction, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
import { StateWord } from '@/components/deployments/sandbox/status-line'
import { replayMask } from '@/lib/replay-privacy'
import { Iconify } from '@everstack/ui/icons'
import { Loader2, Pause, Play, PlayCircle, Trash2 } from 'lucide-react'
import type { AgentTrigger } from '@/server/agent-triggers'
import type { SandboxCron } from '@/server/sandbox'

const { Checkbox, Tooltip, TooltipProvider } = ui

type AutomationView = 'all' | 'triggers' | 'schedules' | 'runs'

const TRIGGER_TYPE_ICONS: Record<string, string> = {
  cron: 'lucide:clock',
  webhook: 'lucide:globe',
  event: 'lucide:zap',
}

const TRIGGER_TYPE_LABELS: Record<string, string> = {
  cron: 'Cron',
  webhook: 'Webhook',
  event: 'Event',
}

// A trigger's circuit breaker, said only when it is not closed.
const CIRCUIT_STATE: Record<string, { label: string; tone: 'warn' | 'bad' }> = {
  open: { label: 'Circuit open', tone: 'bad' },
  half_open: { label: 'Circuit half open', tone: 'warn' },
}

function formatDate(ts?: string | null): string {
  if (!ts) return '--'
  return new Date(ts).toLocaleString([], {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  })
}

function formatRelativeTime(ts: string): string {
  const diff = new Date(ts).getTime() - Date.now()
  if (diff < 0) return 'overdue'
  const mins = Math.floor(diff / 60_000)
  if (mins < 1) return 'in < 1m'
  if (mins < 60) return `in ${mins}m`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `in ${hours}h ${mins % 60}m`
  const days = Math.floor(hours / 24)
  return `in ${days}d ${hours % 24}h`
}

function getPersistentAutomationSessionId(
  agentId: string,
  lifecycleMode?: number,
): string | undefined {
  return lifecycleMode === 2 ? `trp-${agentId}` : undefined
}


export function AgentTriggersTab({ agentId }: { agentId: string }) {
  const { data: agent } = useAgent(agentId)
  const { data: triggers = [], isLoading: triggersLoading } =
    useAgentTriggers(agentId)
  const { data: workflows = [] } = useWorkflows()
  const workflowNameById = useMemo(
    () => new Map(workflows.map((w) => [w.id, w.name])),
    [workflows],
  )
  const trooperSessionId = getPersistentAutomationSessionId(
    agentId,
    agent?.lifecycleMode,
  )
  const {
    data: cronData,
    isLoading: cronsLoading,
    error: cronsError,
  } = useSandboxCrons(trooperSessionId)
  const crons = cronData?.crons ?? []

  // Fetch recent execution history for this agent's crons
  const activeSandboxId = crons[0]?.sandboxId
  const { data: cronTriggerData } = useSandboxTriggers(activeSandboxId, {
    triggerType: 'cron',
    limit: 20,
  })

  const cronNameById = useMemo(
    () => new Map(crons.map((c) => [String(c.id), c.name])),
    [crons],
  )

  const cronScheduleById = useMemo(
    () => new Map(crons.map((c) => [String(c.id), c.schedule])),
    [crons],
  )

  const allRuns = useMemo(() => {
    return (cronTriggerData?.triggers ?? [])
      .filter((t) => cronNameById.has(String(t.triggerId)))
      .sort(
        (a, b) =>
          new Date(b.createdAt).getTime() - new Date(a.createdAt).getTime(),
      )
      .map((t) => ({
        ...t,
        cronName: cronNameById.get(String(t.triggerId)) || 'Scheduled job',
        cronSchedule: cronScheduleById.get(String(t.triggerId)) || '',
      }))
  }, [cronNameById, cronScheduleById, cronTriggerData?.triggers])

  const failedRuns = useMemo(
    () => allRuns.filter((r) => r.status === 'failed'),
    [allRuns],
  )

  const upcomingCrons = useMemo(
    () =>
      crons
        .filter((c) => c.enabled && c.nextRunAt)
        .sort(
          (a, b) =>
            new Date(a.nextRunAt!).getTime() - new Date(b.nextRunAt!).getTime(),
        )
        .slice(0, 5),
    [crons],
  )

  const [createOpen, setCreateOpen] = useState(false)
  const [viewFilter, setViewFilter] = useState<AutomationView>('all')
  const [search, setSearch] = useState('')

  // Auto-switch to Runs tab when failures are first detected
  const hasAutoSwitched = useRef(false)
  useEffect(() => {
    if (failedRuns.length > 0 && !hasAutoSwitched.current) {
      hasAutoSwitched.current = true
      setViewFilter('runs')
    }
  }, [failedRuns.length])
  const [selectedTriggerIds, setSelectedTriggerIds] = useState<string[]>([])
  const [selectedCronIds, setSelectedCronIds] = useState<string[]>([])
  const [selectedTrigger, setSelectedTrigger] = useState<AgentTrigger | null>(
    null,
  )
  const [selectedCron, setSelectedCron] = useState<SandboxCron | null>(null)
  const [runningCronId, setRunningCronId] = useState<string | null>(null)
  const deleteTrigger = useDeleteTrigger()
  const updateTrigger = useUpdateTrigger()
  const testTrigger = useTestTrigger()
  const updateCron = useUpdateCron()
  const deleteCron = useDeleteCron()
  const runCronNow = useRunCronNow()

  const counts = useMemo(
    () => ({
      triggers: triggers.length,
      crons: crons.length,
    }),
    [crons, triggers],
  )

  const query = search.trim().toLowerCase()
  const filteredTriggers = useMemo(
    () =>
      triggers.filter((trigger) => {
        if (!query) return true
        return [
          trigger.name,
          trigger.triggerType,
          trigger.cronExpression,
          trigger.eventType,
          trigger.webhookPath,
        ]
          .filter(Boolean)
          .some((value) => String(value).toLowerCase().includes(query))
      }),
    [query, triggers],
  )

  const filteredCrons = useMemo(
    () =>
      crons.filter((cron) => {
        if (!query) return true
        return [cron.name, cron.schedule, cron.command, cron.lastError]
          .filter(Boolean)
          .some((value) => String(value).toLowerCase().includes(query))
      }),
    [crons, query],
  )

  if (triggersLoading) {
    return <SkelRows count={5} label="Loading automations" lead="dot" lines={2} meta flush className="es-rule-b" />
  }

  const handleCronToggle = (cron: SandboxCron) => {
    updateCron.mutate(
      { cronId: String(cron.id), enabled: !cron.enabled },
      {
        onSuccess: () =>
          toast.success(
            cron.enabled ? 'Schedule disabled' : 'Schedule enabled',
          ),
        onError: (err) => toast.error(err.message),
      },
    )
  }

  const handleCronDelete = (cron: SandboxCron) => {
    deleteCron.mutate(String(cron.id), {
      onSuccess: () => toast.success(`Schedule "${cron.name}" deleted`),
      onError: (err) => toast.error(err.message),
    })
  }

  const handleCronSave = (
    cron: SandboxCron,
    values: {
      name: string
      schedule: string
      command: string
      workDir: string
      timeoutSeconds: number
      autoRecreate: boolean
    },
  ) => {
    updateCron.mutate(
      {
        cronId: String(cron.id),
        name: values.name,
        schedule: values.schedule,
        command: values.command,
        workDir: values.workDir,
        timeoutSeconds: values.timeoutSeconds,
        autoRecreate: values.autoRecreate,
      },
      {
        onSuccess: ({ cron: updatedCron }) => {
          toast.success(`Schedule "${updatedCron.name}" updated`)
          setSelectedCron(updatedCron)
        },
        onError: (err) => toast.error(err.message),
      },
    )
  }

  const cronColumns: ColumnConfig<SandboxCron>[] = [
    {
      id: 'select',
      header: '',
      width: 36,
      minWidth: 36,
      maxWidth: 36,
      resizable: false,
      className: '!px-2',
      render: (cron) => (
        <div data-row-actions>
          <Checkbox
            checked={selectedCronIds.includes(String(cron.id))}
            onCheckedChange={(checked) =>
              toggleCronSelection(String(cron.id), checked === true)
            }
            onClick={(e) => e.stopPropagation()}
            aria-label="Select schedule"
          />
        </div>
      ),
    },
    {
      id: 'name',
      header: 'Name',
      width: 200,
      minWidth: 140,
      render: (cron) => (
        <div className="min-w-0">
          <div className="truncate text-sm font-medium text-brand-main-50" {...replayMask}>
            {cron.name}
          </div>
          <div className="mt-0.5 text-xs text-brand-main-400">
            Changed {formatDate(cron.updatedAt)}
          </div>
        </div>
      ),
    },
    {
      id: 'schedule',
      header: 'Schedule',
      width: 110,
      minWidth: 90,
      render: (cron) => (
        <span className="truncate font-mono text-xs text-brand-main-200">
          {cron.schedule}
        </span>
      ),
    },
    {
      id: 'command',
      header: 'Command',
      width: 280,
      minWidth: 120,
      render: (cron) => (
        <span
          className="block truncate font-mono text-xs text-brand-main-300"
          {...replayMask}
        >
          {cron.command}
        </span>
      ),
    },
    {
      id: 'status',
      header: 'State',
      width: 100,
      minWidth: 90,
      maxWidth: 120,
      render: (cron) => (
        <StateWord tone={cron.enabled ? 'ok' : 'idle'} className="text-xs">
          {cron.enabled ? 'Enabled' : 'Disabled'}
        </StateWord>
      ),
    },
    {
      id: 'runs',
      header: 'Runs',
      width: 70,
      minWidth: 60,
      maxWidth: 90,
      render: (cron) => (
        <span className="text-xs tabular-nums text-brand-main-200">
          {cron.runCount}
          {cron.errorCount > 0 && (
            <span className="ml-1 text-danger">{cron.errorCount} failed</span>
          )}
        </span>
      ),
    },
    {
      id: 'nextRun',
      header: 'Next run',
      width: 120,
      minWidth: 100,
      maxWidth: 140,
      render: (cron) => (
        <span className="text-xs text-brand-main-300">
          {formatDate(cron.nextRunAt)}
        </span>
      ),
    },
    {
      id: 'actions',
      header: '',
      width: 60,
      maxWidth: 80,
      resizable: false,
      render: (cron) => (
        <div data-row-actions className="flex items-center justify-end gap-0.5 pr-3">
          <TooltipProvider>
            <Tooltip content={cron.enabled ? 'Disable' : 'Enable'}>
              <button
                type="button"
                className="rounded p-1.5 text-brand-main-400 transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 disabled:opacity-50"
                onClick={(e) => {
                  e.stopPropagation()
                  handleCronToggle(cron)
                }}
                disabled={updateCron.isPending}
              >
                {cron.enabled ? (
                  <Pause className="size-3.5" />
                ) : (
                  <Play className="size-3.5" />
                )}
              </button>
            </Tooltip>
            <Tooltip
              content={
                runningCronId === String(cron.id) ?'Running...' : 'Run now'
              }
            >
              <button
                type="button"
                className="rounded p-1.5 text-brand-main-400 transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 disabled:opacity-50"
                onClick={(e) => {
                  e.stopPropagation()
                  const id = String(cron.id)
                  setRunningCronId(id)
                  runCronNow.mutate(id, {
                    onSuccess: () => {
                      toast.success(`Schedule "${cron.name}" started`)
                      setRunningCronId(null)
                    },
                    onError: (err) => {
                      toast.error(err.message)
                      setRunningCronId(null)
                    },
                  })
                }}
                disabled={runningCronId === String(cron.id)}
              >
                {runningCronId === String(cron.id) ? (
                  <Loader2 className="size-3.5 animate-spin" />
                ) : (
                  <PlayCircle className="size-3.5" />
                )}
              </button>
            </Tooltip>
            <Tooltip content="Delete">
              <button
                type="button"
                className="rounded p-1.5 text-brand-main-400 transition-colors hover:bg-[var(--es-hover)] hover:text-danger disabled:opacity-50"
                onClick={(e) => {
                  e.stopPropagation()
                  handleCronDelete(cron)
                }}
                disabled={deleteCron.isPending}
              >
                <Trash2 className="size-3.5" />
              </button>
            </Tooltip>
          </TooltipProvider>
        </div>
      ),
    },
  ]

  const showTriggers = viewFilter === 'all' || viewFilter === 'triggers'
  const showSchedules = viewFilter === 'all' || viewFilter === 'schedules'
  const showRuns = viewFilter === 'runs'

  const toggleTriggerSelection = (id: string, checked: boolean) => {
    setSelectedTriggerIds((current) =>
      checked
        ? [...current.filter((item) => item !== id), id]
        : current.filter((item) => item !== id),
    )
  }

  const toggleCronSelection = (id: string, checked: boolean) => {
    setSelectedCronIds((current) =>
      checked
        ? [...current.filter((item) => item !== id), id]
        : current.filter((item) => item !== id),
    )
  }

  const bulkUpdateTriggers = (enabled: boolean) => {
    for (const id of selectedTriggerIds) {
      updateTrigger.mutate({ id, enabled })
    }
    toast.success(
      enabled ? 'Selected triggers enabled' : 'Selected triggers disabled',
    )
    setSelectedTriggerIds([])
  }

  const bulkDeleteTriggers = () => {
    for (const id of selectedTriggerIds) {
      deleteTrigger.mutate(id)
    }
    toast.success('Selected triggers deleted')
    setSelectedTriggerIds([])
  }

  const bulkUpdateCrons = (enabled: boolean) => {
    for (const id of selectedCronIds) {
      updateCron.mutate({ cronId: id, enabled })
    }
    toast.success(
      enabled ? 'Selected schedules enabled' : 'Selected schedules disabled',
    )
    setSelectedCronIds([])
  }

  const bulkDeleteCrons = () => {
    for (const id of selectedCronIds) {
      deleteCron.mutate(id)
    }
    toast.success('Selected schedules deleted')
    setSelectedCronIds([])
  }

  return (
    <div className="flex flex-col h-full">
      {/* One row: the views on the left, search and New trigger on the right. */}
      <div className="flex h-11 shrink-0 items-center gap-2 border-b border-[var(--es-edge)] px-4">
        <PageViews<AutomationView>
          label="Automations"
          tabs={[
            { key: 'all', label: 'All' },
            { key: 'triggers', label: 'Triggers', count: counts.triggers },
            { key: 'schedules', label: 'Schedules', count: trooperSessionId && !cronsLoading ? counts.crons : undefined },
            {
              key: 'runs',
              label: 'Runs',
              count: failedRuns.length > 0 ? failedRuns.length : undefined,
              countTone: 'alert',
            },
          ]}
          value={viewFilter}
          onChange={setViewFilter}
        />
        <span className="flex-1" />
        <ToolbarSearch
          value={search}
          onChange={setSearch}
          placeholder="Search automations"
          label="Search automations"
          className="max-md:w-28"
        />
        <PrimaryAction label="New trigger" className="h-7" onClick={() => setCreateOpen(true)} />
      </div>

      {/* ── Content ─────────────────────────────────────────────── */}
      <div className="flex-1 min-h-0 overflow-y-auto">
        {showTriggers && (
          <section>
            <SectionHeader title="Triggers" count={filteredTriggers.length} />

            {filteredTriggers.length === 0 ? (
              <EmptyAutomationState
                title={triggers.length === 0 ? 'No triggers yet' : 'No triggers match'}
                description={
                  triggers.length === 0
                    ? 'A trigger runs this agent on a cron schedule, a webhook call or an event.'
                    : 'Nothing here has those words in its name, schedule or path.'
                }
              />
            ) : (
              <div>
                <BulkActionBar
                  count={selectedTriggerIds.length}
                  noun="triggers"
                  onEnable={() => bulkUpdateTriggers(true)}
                  onDisable={() => bulkUpdateTriggers(false)}
                  onDelete={bulkDeleteTriggers}
                />
                {filteredTriggers.map((t) => (
                  <div
                    key={t.id}
                    className="flex min-h-11 cursor-pointer items-center justify-between gap-3 border-b border-[var(--es-edge)] px-4 py-2 transition-colors hover:bg-[var(--es-hover)]"
                    onClick={() => setSelectedTrigger(t)}
                  >
                    <div className="flex min-w-0 flex-1 items-center gap-3">
                      <Checkbox
                        checked={selectedTriggerIds.includes(t.id)}
                        onCheckedChange={(checked) =>
                          toggleTriggerSelection(t.id, checked === true)
                        }
                        onClick={(e) => e.stopPropagation()}
                        aria-label="Select trigger"
                      />
                      <Iconify.Icon
                        icon={TRIGGER_TYPE_ICONS[t.triggerType] ?? 'lucide:settings'}
                        className="size-3.5 shrink-0 text-brand-main-400"
                        aria-hidden
                      />
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-sm font-medium text-brand-main-50" {...replayMask}>
                          {t.name}
                        </div>
                        {/* One line that truncates: type, what fires it, what it starts. */}
                        <div className="truncate text-xs text-brand-main-400">
                          {TRIGGER_TYPE_LABELS[t.triggerType] ?? t.triggerType}
                          {t.triggerType === 'cron' && t.cronExpression && (
                            <span className="ml-2 font-mono">{t.cronExpression}</span>
                          )}
                          {t.triggerType === 'webhook' && t.webhookPath && (
                            <span className="ml-2 font-mono" {...replayMask}>/{t.webhookPath}</span>
                          )}
                          {t.triggerType === 'event' && t.eventType && (
                            <span className="ml-2" {...replayMask}>{t.eventType}</span>
                          )}
                          <span className="ml-2">
                            {t.workflowId ? (
                              <>
                                starts{' '}
                                <Link
                                  to="/deployments/studio/$workflowId"
                                  params={{ workflowId: t.workflowId }}
                                  onClick={(e) => e.stopPropagation()}
                                  className="text-brand-main-200 underline decoration-dashed decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50"
                                  {...replayMask}
                                >
                                  {workflowNameById.get(t.workflowId) || t.workflowId}
                                </Link>
                              </>
                            ) : (
                              'starts this agent'
                            )}
                          </span>
                        </div>
                      </div>
                    </div>

                    <div className="flex shrink-0 items-center gap-3">
                      {t.circuitState && CIRCUIT_STATE[t.circuitState] && (
                        <StateWord tone={CIRCUIT_STATE[t.circuitState].tone} className="text-xs">
                          {CIRCUIT_STATE[t.circuitState].label}
                        </StateWord>
                      )}
                      <StateWord tone={t.enabled ? 'ok' : 'idle'} className="text-xs md:w-20">
                        {t.enabled ? 'Active' : 'Disabled'}
                      </StateWord>
                      {/* The menu renders in a portal; stop its clicks before the row opens. */}
                      <div data-row-actions onClick={(e) => e.stopPropagation()}>
                        <RowMenu label="Trigger actions">
                          <RowMenuItem icon="lucide:play" label="Test now" onSelect={() => testTrigger.mutate(t.id)} />
                          <RowMenuItem
                            icon={t.enabled ? 'lucide:pause' : 'lucide:play-circle'}
                            label={t.enabled ? 'Disable' : 'Enable'}
                            onSelect={() => updateTrigger.mutate({ id: t.id, enabled: !t.enabled })}
                          />
                          <RowMenuItem icon="lucide:panel-right-open" label="Details" onSelect={() => setSelectedTrigger(t)} />
                        </RowMenu>
                      </div>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </section>
        )}

        {showSchedules && (
          <section>
            <SectionHeader title="Sandbox schedules" count={trooperSessionId && !cronsLoading && !cronsError ? filteredCrons.length : undefined} />

            {!trooperSessionId ? (
              <EmptyAutomationState
                title="Only persistent agents have sandbox schedules"
                description="Cron jobs live inside a persistent agent's long-running sandbox."
              />
            ) : cronsLoading ? (
              <SkelRows count={3} label="Loading schedules" lead="dot" lines={1} meta flush className="es-rule-b" />
            ) : cronsError ? (
              <p role="alert" className="border-b border-[var(--es-edge)] px-4 py-3 text-[13px] text-danger">
                Could not load sandbox schedules. {cronsError.message}
              </p>
            ) : filteredCrons.length === 0 ? (
              <EmptyAutomationState
                title={crons.length === 0 ? 'No sandbox schedules yet' : 'No schedules match'}
                description={
                  crons.length === 0
                    ? 'Cron jobs the agent creates in its sandbox show up here.'
                    : 'Nothing here has those words in its name, schedule or command.'
                }
              />
            ) : (
              <div>
                <BulkActionBar
                  count={selectedCronIds.length}
                  noun="schedules"
                  onEnable={() => bulkUpdateCrons(true)}
                  onDisable={() => bulkUpdateCrons(false)}
                  onDelete={bulkDeleteCrons}
                />
                <ResponsiveTable
                  columns={cronColumns}
                  data={filteredCrons}
                  minTableWidth="100%"
                  rowKey={(cron) => cron.id}
                  onRowClick={(cron) => setSelectedCron(cron)}
                  rowClassName="min-h-11 cursor-pointer transition-colors hover:bg-[var(--es-hover)]"
                  forceLeftAlign
                />
              </div>
            )}
          </section>
        )}

        {/* ── Runs view ─────────────────────────────────────── */}
        {showRuns && (
          <>
            {/* Failures — always pinned at top */}
            {failedRuns.length > 0 && (
              <section>
                <SectionHeader title="Failed" count={failedRuns.length} tone="bad" />
                {failedRuns.map((run) => (
                  <div
                    key={run.id}
                    className="border-b border-[var(--es-edge)] px-4 py-2.5"
                  >
                    <div className="flex items-center justify-between gap-4">
                      <div className="min-w-0 flex-1">
                        <div className="text-sm text-brand-main-50" {...replayMask}>
                          {run.cronName}
                        </div>
                        <div className="mt-0.5 flex items-center gap-2 text-xs text-brand-main-400">
                          <span>{new Date(run.createdAt).toLocaleString()}</span>
                          {run.cronSchedule && (
                            <span className="font-mono text-brand-main-500">{run.cronSchedule}</span>
                          )}
                        </div>
                      </div>
                      <div className="flex shrink-0 items-center gap-2 text-xs">
                        <StateWord tone="bad" className="text-xs">Failed</StateWord>
                        <span className="tabular-nums text-brand-main-400">
                          {Number(run.durationMs ?? 0).toLocaleString()} ms
                        </span>
                      </div>
                    </div>
                    {run.error && (
                      <div className="mt-1.5 whitespace-pre-wrap break-all font-mono text-xs text-danger" {...replayMask}>
                        {run.error}
                      </div>
                    )}
                  </div>
                ))}
              </section>
            )}

            {/* Upcoming schedules */}
            {upcomingCrons.length > 0 && (
              <section>
                <SectionHeader title="Up next" count={upcomingCrons.length} />
                {upcomingCrons.map((cron) => (
                  <div
                    key={cron.id}
                    className="flex items-center justify-between gap-4 border-b border-[var(--es-edge)] px-4 py-2.5"
                  >
                    <div className="min-w-0 flex-1">
                      <div className="text-sm text-brand-main-50" {...replayMask}>{cron.name}</div>
                      <div className="mt-0.5 font-mono text-xs text-brand-main-400">
                        {cron.schedule}
                      </div>
                    </div>
                    <span className="shrink-0 text-xs text-brand-main-300">
                      {formatRelativeTime(cron.nextRunAt!)}
                    </span>
                  </div>
                ))}
              </section>
            )}

            {/* All recent runs */}
            <section>
              <SectionHeader title="Recent runs" count={allRuns.length} />
              {allRuns.length === 0 ? (
                <EmptyAutomationState
                  title="No runs yet"
                  description="Each schedule run shows up here with its result and how long it took."
                />
              ) : (
                allRuns.slice(0, 30).map((run) => (
                  <div
                    key={run.id}
                    className="border-b border-[var(--es-edge)] px-4 py-2.5"
                  >
                    <div className="flex items-center justify-between gap-4">
                      <div className="min-w-0 flex-1">
                        <div className="text-sm text-brand-main-50" {...replayMask}>
                          {run.cronName}
                        </div>
                        <div className="mt-0.5 flex items-center gap-2 text-xs text-brand-main-400">
                          <span>{new Date(run.createdAt).toLocaleString()}</span>
                          {run.cronSchedule && (
                            <span className="font-mono text-brand-main-500">{run.cronSchedule}</span>
                          )}
                        </div>
                      </div>
                      <div className="flex shrink-0 items-center gap-2 text-xs">
                        <StateWord
                          tone={run.status === 'completed' ? 'ok' : run.status === 'failed' ? 'bad' : 'warn'}
                          busy={run.status === 'running'}
                          className="text-xs"
                        >
                          {run.status === 'completed' ? 'Completed' : run.status === 'failed' ? 'Failed' : run.status === 'running' ? 'Running' : run.status}
                        </StateWord>
                        <span className="tabular-nums text-brand-main-400">
                          {Number(run.durationMs ?? 0).toLocaleString()} ms
                        </span>
                      </div>
                    </div>
                    {run.error && (
                      <div className="mt-1.5 whitespace-pre-wrap break-all font-mono text-xs text-danger" {...replayMask}>
                        {run.error}
                      </div>
                    )}
                  </div>
                ))
              )}
            </section>
          </>
        )}
      </div>

      <CreateTriggerDialog
        agentId={agentId}
        open={createOpen}
        onOpenChange={setCreateOpen}
      />

      {selectedTrigger && (
        <TriggerDetailSheet
          trigger={selectedTrigger}
          open={!!selectedTrigger}
          onOpenChange={(open) => !open && setSelectedTrigger(null)}
          onDelete={() => {
            deleteTrigger.mutate(selectedTrigger.id)
            setSelectedTrigger(null)
          }}
        />
      )}

      {selectedCron && (
        <SandboxCronDetailSheet
          cron={selectedCron}
          open={!!selectedCron}
          onOpenChange={(open) => !open && setSelectedCron(null)}
          onToggle={() => handleCronToggle(selectedCron)}
          onSave={(values) => handleCronSave(selectedCron, values)}
          onDelete={() => {
            handleCronDelete(selectedCron)
            setSelectedCron(null)
          }}
          onRunNow={() =>
            runCronNow.mutate(String(selectedCron.id), {
              onSuccess: () =>
                toast.success(`Schedule "${selectedCron.name}" started`),
              onError: (err) => toast.error(err.message),
            })
          }
          isUpdating={updateCron.isPending}
          isDeleting={deleteCron.isPending}
          isRunning={runCronNow.isPending}
          isSaving={updateCron.isPending}
        />
      )}
    </div>
  )
}

// ── Sub-components ────────────────────────────────────────────────────

/** A section's head: its name and how many rows it holds. */
function SectionHeader({ title, count, tone }: { title: string; count?: number; tone?: 'bad' }) {
  return (
    <div className="flex h-9 items-center gap-2 border-b border-[var(--es-edge)] px-4 text-[13px]">
      <span className={tone === 'bad' ? 'font-medium text-danger' : 'font-medium text-brand-main-50'}>{title}</span>
      {count !== undefined && <span className="tabular-nums text-brand-main-400">{count.toLocaleString()}</span>}
    </div>
  )
}

/** A quiet sentence in place of a section's rows. */
function EmptyAutomationState({ title, description }: { title: string; description: string }) {
  return (
    <div className="border-b border-[var(--es-edge)] px-4 py-3 text-[13px]">
      <span className="text-brand-main-100">{title}.</span>{' '}
      <span className="text-brand-main-400">{description}</span>
    </div>
  )
}

function BulkActionBar({
  count,
  noun,
  onEnable,
  onDisable,
  onDelete,
}: {
  count: number
  noun: string
  onEnable: () => void
  onDisable: () => void
  onDelete: () => void
}) {
  if (count === 0) return null

  return (
    <div className="flex items-center gap-2 border-b border-[var(--es-edge)] bg-[var(--es-hover)] px-4 py-1.5 text-xs">
      <span className="text-brand-main-300">{count} selected</span>
      <button
        type="button"
        onClick={onEnable}
        className="rounded px-2 py-0.5 text-brand-main-200 transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50"
      >
        Enable {noun}
      </button>
      <button
        type="button"
        onClick={onDisable}
        className="rounded px-2 py-0.5 text-brand-main-200 transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50"
      >
        Disable {noun}
      </button>
      <button
        type="button"
        onClick={onDelete}
        className="rounded px-2 py-0.5 text-danger transition-colors hover:bg-danger-surface"
      >
        Delete {noun}
      </button>
    </div>
  )
}
