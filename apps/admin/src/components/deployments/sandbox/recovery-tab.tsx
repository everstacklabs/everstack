import { useEffect, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import {
  sandboxRecovery,
  type BackupPolicy,
  type BackupSettings,
  type RecoveryOperation,
} from '@/server/sandbox'
import { useSandboxContext } from './sandbox-context'
import { isSandboxRunning } from './lifecycle'
import { ConsoleConfirm } from './console-panel'
import { usePermissions } from '@/hooks/auth/use-permissions'

const { Button, Input, Label } = ui
const GiB = 1024 ** 3
const bytes = (n?: string) => `${(Number(n ?? 0) / GiB).toFixed(2)} GiB`
const usd = (n?: string) => `$${Number(n ?? 0).toFixed(2)}`

// A recovery operation's state is its own (queued, capturing, completed,
// failed) until a fork or restore has a child sandbox; from then on the
// server reports the child's lifecycle state. Any settled child state ends
// the operation, including one that has since stopped or been deleted.
const SETTLED_STATES = new Set([
  'completed', 'failed', 'error', 'terminated',
  'running', 'sleeping', 'stopped', 'archived',
])
export const operationFinished = (state?: string) => SETTLED_STATES.has(state ?? '')

/** One plain sentence for where a recovery operation is. */
export function operationMessage(op: Pick<RecoveryOperation, 'state' | 'kind' | 'errorCode'>): string {
  const capture = op.kind === 'capture'
  switch (op.state) {
    case 'queued':
    case 'capturing':
      return capture ? 'Creating a recovery point…' : 'Preparing the new sandbox…'
    case 'completed':
      return capture ? 'Recovery point created.' : 'The new sandbox is ready.'
    case 'running':
      return 'The new sandbox is running.'
    case 'sleeping':
    case 'stopped':
    case 'archived':
      return 'The new sandbox was created and is now stopped.'
    case 'terminated':
      return 'The new sandbox was created and has since been deleted.'
    case 'failed':
    case 'error':
      return capture
        ? "Couldn't create the recovery point. Make sure the sandbox is running and try again."
        : "Couldn't create the new sandbox. Try again, and contact support if it keeps failing."
    default:
      return 'Starting the new sandbox…'
  }
}

/** Recovery settings for one sandbox; shared with the section list. */
export function useRecoverySettings(id: string | undefined, tenantId: string | undefined) {
  return useQuery({
    queryKey: ['sandbox-backup-settings', tenantId, id],
    queryFn: () => sandboxRecovery.settings(id!),
    enabled: !!id,
    retry: false,
  })
}

/** Recovery is worth showing only when the server can capture or restore. */
export const recoveryAvailable = (settings?: BackupSettings) =>
  !!settings && (!!settings.captureEnabled || !!settings.restoreEnabled)

export function RecoveryTab() {
  const { activeSandboxId: id, instances } = useSandboxContext()
  const instance = instances.find((i) => i.id === id)
  const running = !!instance && isSandboxRunning(instance)
  const { can } = usePermissions()
  const canEdit = can('resource:edit')
  const canDelete = can('resource:delete')
  const cache = useQueryClient()
  const scope = [instance?.tenantId, id]
  const [allSources, setAllSources] = useState(false)
  const settings = useRecoverySettings(id, instance?.tenantId)
  const captureEnabled = !!settings.data?.captureEnabled
  const restoreEnabled = !!settings.data?.restoreEnabled
  const forkEnabled = !!settings.data?.filesystemForkEnabled
  // New points only appear while captures can run against a started sandbox.
  const livePoints = captureEnabled && running
  const points = useQuery({
    queryKey: ['sandbox-checkpoints', ...scope, allSources],
    queryFn: () => sandboxRecovery.list(allSources ? '' : id!),
    enabled: !!id,
    refetchInterval: livePoints ? 15000 : false,
    retry: false,
  })
  // Recovery billing is not active while the server reports shadow billing,
  // so there is nothing to estimate for the customer.
  const estimate = useQuery({
    queryKey: ['sandbox-recovery-estimate', ...scope],
    queryFn: sandboxRecovery.estimate,
    enabled: !!id && settings.isSuccess && !settings.data?.shadowBilling,
    refetchInterval: livePoints ? 30000 : false,
  })
  const [operation, setOperation] = useState<RecoveryOperation>()
  const [name, setName] = useState('')
  const [deleting, setDeleting] = useState<string>()
  const requestKeys = useRef(new Map<string, string>())
  useEffect(() => {
    setOperation(undefined)
    setDeleting(undefined)
    requestKeys.current.clear()
  }, [id])
  const job = useQuery({
    queryKey: ['sandbox-recovery-operation', ...scope, operation?.operationId],
    queryFn: () => sandboxRecovery.operation(operation!.operationId),
    enabled: !!operation,
    refetchInterval: (query) =>
      operationFinished(query.state.data?.state) ? false : 1500,
    retry: false,
  })
  const current = job.data ?? operation
  useEffect(() => {
    if (operationFinished(job.data?.state)) {
      cache.invalidateQueries({ queryKey: ['sandbox-checkpoints'] })
      cache.invalidateQueries({ queryKey: ['sandbox-instances'] })
      cache.invalidateQueries({ queryKey: ['sandbox-recovery-estimate'] })
    }
  }, [job.data?.state, cache])
  const action = useMutation({
    mutationFn: async ({
      kind,
      checkpoint,
    }: {
      kind: 'capture' | 'fork' | 'restore'
      checkpoint?: string
    }) => {
      const intent = JSON.stringify([
        kind,
        id,
        checkpoint,
        kind === 'capture' ? '' : name,
      ])
      const key = requestKeys.current.get(intent) ?? crypto.randomUUID()
      requestKeys.current.set(intent, key)
      const op =
        kind === 'capture'
          ? await sandboxRecovery.capture(id!, key)
          : kind === 'fork'
            ? await sandboxRecovery.fork(id!, key, name)
            : await sandboxRecovery.restore(checkpoint!, key, name)
      requestKeys.current.delete(intent)
      return op
    },
    // Not every response names its kind; keep the one that was launched.
    onSuccess: (op, vars) => setOperation({ ...op, kind: op.kind || vars.kind }),
    onError: (error: Error) => toast.error(error.message),
  })
  const remove = useMutation({
    mutationFn: sandboxRecovery.delete,
    onSuccess: () => {
      setDeleting(undefined)
      cache.invalidateQueries({ queryKey: ['sandbox-checkpoints'] })
    },
    onError: (error: Error) => {
      setDeleting(undefined)
      toast.error(error.message)
    },
  })
  const busy = action.isPending || (!!current && !operationFinished(current.state))
  if (!id) return null
  if (settings.isLoading) return null
  if (!recoveryAvailable(settings.data))
    return (
      <p className="p-4 text-sm opacity-70">
        Recovery isn't available on this deployment.
      </p>
    )
}

function PolicyEditor({
  id,
  settings,
  canEdit,
  onSaved,
}: {
  id: string
  settings: BackupSettings
  canEdit: boolean
  onSaved: () => void
}) {
  const [enabled, setEnabled] = useState(settings.policy?.enabled ?? false)
  const [interval, setInterval] = useState(
    String(settings.policy?.intervalSeconds ?? 0),
  )
  const [retention, setRetention] = useState(
    String(
      Number(
        settings.policy?.retentionSeconds || settings.maxRetentionSeconds,
      ) / 3600,
    ),
  )
  const save = useMutation({
    mutationFn: (policy: BackupPolicy) => sandboxRecovery.policy(id, policy),
    onSuccess: () => {
      toast.success('Backup policy saved')
      onSaved()
    },
    onError: (error: Error) => toast.error(error.message),
  })
  const submit = () => {
    const hours = Number(retention)
    const maxHours = Number(settings.maxRetentionSeconds) / 3600
    const saved = Number(settings.policy?.retentionSeconds ?? 0)
    const unchanged = saved > 0 && Math.round(hours * 3600) === saved
    if (enabled && !unchanged && (!Number.isInteger(hours) || hours <= 0 || (maxHours > 0 && hours > maxHours))) {
      toast.error(
        maxHours > 0
          ? `Keep recovery points for a whole number of hours, from 1 to ${maxHours}`
          : 'Keep recovery points for a whole number of hours, at least 1',
      )
      return
    }
    // The server also wants per-sandbox limits. They are not something to
    // tune here, so send the saved values or the plan's allowance.
    save.mutate({
      ...settings.policy,
      enabled,
      intervalSeconds: interval,
      retentionSeconds: String(unchanged ? saved : hours * 3600),
      maxRecoveryPoints:
        settings.policy?.maxRecoveryPoints || settings.maxRecoveryPoints,
      maxStoredBytes: String(
        settings.policy?.maxStoredBytes || settings.includedRetainedBytes,
      ),
      maxWorkBytes: String(
        settings.policy?.maxWorkBytes || settings.monthlyScanBytes,
      ),
    })
  }
  const minimum = Number(settings.minimumIntervalSeconds ?? 0)
  return (
    <section className="rounded-lg border border-brand-main-700 p-4 space-y-3">
      <h3 className="font-medium">Backup policy</h3>
      <label className="flex gap-2 text-sm">
        <input
          type="checkbox"
          checked={enabled}
          onChange={(e) => setEnabled(e.target.checked)}
          disabled={!canEdit || (!settings.captureEnabled && !enabled)}
        />
        Use a backup policy
      </label>
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        <div>
          <Label htmlFor="backup-cadence">Schedule</Label>
          <select
            id="backup-cadence"
            value={interval}
            onChange={(e) => setInterval(e.target.value)}
            disabled={!canEdit}
            className="w-full rounded border border-brand-main-600 bg-brand-main-900 p-2 text-sm"
          >
            <option value="0">Manual</option>
            {minimum > 0 && minimum <= 86400 && (
              <option value="86400">Daily</option>
            )}
            {minimum > 0 && minimum <= 3600 && (
              <option value="3600">Hourly</option>
            )}
          </select>
        </div>
        <div>
          <Label htmlFor="backup-retention">Keep for (hours)</Label>
          <Input
            id="backup-retention"
            type="number"
            min="1"
            step="1"
            value={retention}
            disabled={!canEdit}
            onChange={(e) => setRetention(e.target.value)}
          />
        </div>
      </div>
      <p className="text-xs opacity-60">
        Schedules aim for an interval, not a guarantee. A stopped sandbox or a
        failed capture can leave the latest recovery point older than planned.
      </p>
      {settings.lastPolicyError && (
        <p role="alert" className="text-sm text-amber-400">
          The last scheduled recovery point wasn't created. Check that the
          sandbox is running.
        </p>
      )}
      <Button variant="outline" disabled={save.isPending || !canEdit} onClick={submit}>
        Save policy
      </Button>
    </section>
  )
}
