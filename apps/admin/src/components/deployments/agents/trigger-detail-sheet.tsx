import { ListEmpty } from '@/components/layout/shell/list-empty'
import { History } from 'lucide-react'
import { SlidingTabsList, SlidingTabsTrigger } from '@everstack/ui/rows'
import {
  useTriggerExecutions,
  useTestTrigger,
  useUpdateTrigger,
} from '@/hooks/deployments/use-agent-triggers'
import { ui } from '@everstack/ui'
import { formatTimestamp } from '@everstack/utils/functions/index'
import type { AgentTrigger } from '@/server/agent-triggers'

const {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetBody,
  Button,
  Tabs,
  TabsContent,

} = ui

const STATUS_COLORS: Record<string, string> = {
  completed:
    'bg-success-surface-strong text-success border border-success-border',
  failed: 'bg-danger-surface-strong text-danger border border-danger-border',
  running:
    'bg-info-surface-strong text-info border border-info-border',
  pending: 'bg-warning-surface-strong text-warning border border-warning-border',
  timeout: 'bg-warning-surface-strong text-warning border border-warning-border',
  skipped:
    'bg-brand-main-500/30 text-brand-main-200 border border-brand-main-500/25',
}

type Props = {
  trigger: AgentTrigger
  open: boolean
  onOpenChange: (open: boolean) => void
  onDelete: () => void
}

export function TriggerDetailSheet({
  trigger,
  open,
  onOpenChange,
  onDelete,
}: Props) {
  const { data: execData } = useTriggerExecutions(trigger.id, 20)
  const testTrigger = useTestTrigger()
  const updateTrigger = useUpdateTrigger()

  const executions = execData?.executions ?? []

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        className="flex h-[100vh] w-full flex-col overflow-hidden sm:max-w-[620px]"
      >
        <SheetHeader>
          <SheetTitle className="flex items-center gap-2">
            {trigger.name}
            <span
              className={`rounded px-1.5 py-0.5 text-[10px] font-medium ${trigger.enabled ? 'bg-success-surface-strong text-success border border-success-border' : 'bg-brand-main-500/30 text-brand-main-200 border border-brand-main-500/25'}`}
            >
              {trigger.enabled ? 'Active' : 'Disabled'}
            </span>
          </SheetTitle>
        </SheetHeader>

        <SheetBody className="flex-1 overflow-y-auto py-4 scrollbar-macos">
          <Tabs defaultValue="details" className="space-y-4">
            <div className="flex items-center justify-between gap-3">
              <SlidingTabsList>
                <SlidingTabsTrigger value="details">
                  Details
                </SlidingTabsTrigger>
                <SlidingTabsTrigger value="circuit">
                  Circuit Breaker
                </SlidingTabsTrigger>
                <SlidingTabsTrigger value="executions">
                  Executions ({execData?.total ?? 0})
                </SlidingTabsTrigger>
              </SlidingTabsList>

              <div className="flex items-center gap-2">
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => testTrigger.mutate(trigger.id)}
                  disabled={testTrigger.isPending}
                >
                  {testTrigger.isPending ? 'Firing...' : 'Test Fire'}
                </Button>
              </div>
            </div>

            <TabsContent value="details" className="mt-0 space-y-4">
              <div className="grid grid-cols-2 gap-3">
                <ConfigField label="Type" value={trigger.triggerType} />
                {trigger.triggerType === 'cron' && (
                  <>
                    <ConfigField
                      label="Expression"
                      value={trigger.cronExpression}
                      mono
                    />
                    <ConfigField
                      label="Timezone"
                      value={trigger.cronTimezone || 'UTC'}
                    />
                  </>
                )}
                {trigger.triggerType === 'webhook' && trigger.webhookPath && (
                  <ConfigField
                    label="Webhook Path"
                    value={`/v1/triggers/webhook/${trigger.webhookPath}`}
                    mono
                  />
                )}
                {trigger.triggerType === 'event' && (
                  <>
                    <ConfigField
                      label="Source Agent"
                      value={trigger.eventSourceAgentId}
                      mono
                    />
                    <ConfigField
                      label="Event Type"
                      value={trigger.eventType}
                    />
                  </>
                )}
                <ConfigField
                  label="Timeout"
                  value={`${trigger.timeoutSeconds}s`}
                />
                <ConfigField
                  label="Max Retries"
                  value={String(trigger.maxRetries)}
                />
                <ConfigField
                  label="Max Concurrent"
                  value={String(trigger.maxConcurrent)}
                />
                <ConfigField
                  label="Created"
                  value={formatTimestamp(trigger.createdAt)}
                />
              </div>

              {trigger.inputTemplate && (
                <div className="space-y-2">
                  <div className="text-[10px] uppercase tracking-wide text-white/40 light:text-black/40">
                    Input Template
                  </div>
                  <div className="whitespace-pre-wrap rounded border border-brand-main-600 bg-brand-main-900/50 p-3 font-mono text-xs text-brand-main-100">
                    {trigger.inputTemplate}
                  </div>
                </div>
              )}
            </TabsContent>

            <TabsContent value="circuit" className="mt-0 space-y-4">
              <div className="flex items-center gap-3">
                <span
                  className={`rounded px-2 py-1 text-xs font-medium ${
                    trigger.circuitState === 'closed'
                      ? 'bg-success-surface-strong text-success border border-success-border'
                      : trigger.circuitState === 'open'
                        ? 'bg-danger-surface-strong text-danger border border-danger-border'
                        : 'bg-warning-surface-strong text-warning border border-warning-border'
                  }`}
                >
                  {trigger.circuitState || 'closed'}
                </span>
                <span className="text-xs text-white/40 light:text-black/40">
                  {trigger.consecutiveFailures} consecutive failures
                </span>
                {trigger.circuitState === 'open' && (
                  <Button
                    size="sm"
                    variant="outline"
                    className="h-6 text-xs"
                    onClick={() =>
                      updateTrigger.mutate({
                        id: trigger.id,
                        enabled: trigger.enabled,
                      })
                    }
                  >
                    Reset
                  </Button>
                )}
              </div>
            </TabsContent>

            <TabsContent value="executions" className="mt-0 space-y-3">
              {executions.length === 0 ? (
                <ListEmpty compact icon={History} title="No executions">
                  Executions appear here when this trigger fires.
                </ListEmpty>
              ) : (
                <div className="space-y-1.5">
                  {executions.map((exec) => (
                    <div
                      key={exec.id}
                      className="flex items-center justify-between rounded border border-brand-main-600 bg-brand-main-900/50 p-2 text-xs"
                    >
                      <div className="flex items-center gap-2">
                        <span
                          className={`rounded px-1.5 py-0.5 text-[10px] font-medium ${STATUS_COLORS[exec.status] ?? ''}`}
                        >
                          {exec.status}
                        </span>
                        <span className="text-white/50 light:text-black/50">#{exec.attempt}</span>
                      </div>
                      <div className="flex items-center gap-3 text-white/40 light:text-black/40">
                        {exec.durationMs > 0 && (
                          <span>{exec.durationMs}ms</span>
                        )}
                        <span>{formatTimestamp(exec.startedAt)}</span>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </TabsContent>
          </Tabs>
        </SheetBody>

        <div className="border-t border-brand-main-700 px-6 py-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Button
              size="sm"
              variant="outline"
              onClick={() =>
                updateTrigger.mutate({
                  id: trigger.id,
                  enabled: !trigger.enabled,
                })
              }
            >
              {trigger.enabled ? 'Disable' : 'Enable'}
            </Button>
            <Button size="sm" variant="destructive" onClick={onDelete}>
              Delete
            </Button>
          </div>
        </div>
      </SheetContent>
    </Sheet>
  )
}

function ConfigField({
  label,
  value,
  mono,
}: {
  label: string
  value: string
  mono?: boolean
}) {
  return (
    <div className="space-y-0.5">
      <div className="text-[10px] uppercase tracking-wide text-white/40 light:text-black/40">
        {label}
      </div>
      <div
        className={`truncate text-sm text-brand-main-100 ${mono ? 'font-mono text-xs' : ''}`}
      >
        {value || '-'}
      </div>
    </div>
  )
}
