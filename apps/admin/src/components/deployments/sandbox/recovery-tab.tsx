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

const { Button, Input, Label } = ui
const GiB = 1024 ** 3
const bytes = (n?: string) => `${(Number(n ?? 0) / GiB).toFixed(2)} GiB`
const finished = (s?: string) =>
  ['completed', 'running', 'failed', 'error', 'terminated'].includes(s ?? '')

export function RecoveryTab() {
  const { activeSandboxId: id, instances } = useSandboxContext()
  const instance = instances.find((i) => i.id === id)
  const cache = useQueryClient()
  const scope = [instance?.tenantId, id]
  const [allSources, setAllSources] = useState(false)
  const settings = useQuery({
    queryKey: ['sandbox-backup-settings', ...scope],
    queryFn: () => sandboxRecovery.settings(id!),
    enabled: !!id,
    retry: false,
  })
  const points = useQuery({
    queryKey: ['sandbox-checkpoints', ...scope, allSources],
    queryFn: () => sandboxRecovery.list(allSources ? '' : id!),
    enabled: !!id,
    refetchInterval: 15000,
    retry: false,
  })
  const estimate = useQuery({
    queryKey: ['sandbox-recovery-estimate', ...scope],
    queryFn: sandboxRecovery.estimate,
    enabled: !!id && settings.isSuccess,
    refetchInterval: 30000,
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
      finished(query.state.data?.state) ? false : 1500,
    retry: false,
  })
  const current = job.data ?? operation
  useEffect(() => {
    if (finished(job.data?.state)) {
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
    onSuccess: setOperation,
    onError: (error: Error) => toast.error(error.message),
  })
  const remove = useMutation({
    mutationFn: sandboxRecovery.delete,
    onSuccess: () => {
      setDeleting(undefined)
      cache.invalidateQueries({ queryKey: ['sandbox-checkpoints'] })
    },
    onError: (error: Error) => toast.error(error.message),
  })
  const busy = action.isPending || (!!current && !finished(current.state))
  if (!id)
    return <p className="p-4">Select a sandbox to view its recovery points.</p>
}

function PolicyEditor({
  id,
  settings,
  onSaved,
}: {
  id: string
  settings: BackupSettings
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
  const [points, setPoints] = useState(
    String(settings.policy?.maxRecoveryPoints || settings.maxRecoveryPoints),
  )
  const [storage, setStorage] = useState(
    String(
      Number(
        settings.policy?.maxStoredBytes || settings.includedRetainedBytes,
      ) / GiB,
    ),
  )
  const [work, setWork] = useState(
    String(
      Number(settings.policy?.maxWorkBytes || settings.monthlyScanBytes) / GiB,
    ),
  )
  const [beforeAction, setBeforeAction] = useState(
    settings.policy?.beforeRiskyAction ?? false,
  )
  const [required, setRequired] = useState(settings.policy?.required ?? false)
  const save = useMutation({
    mutationFn: (policy: BackupPolicy) => sandboxRecovery.policy(id, policy),
    onSuccess: () => {
      toast.success('Backup policy saved')
      onSaved()
    },
    onError: (error: Error) => toast.error(error.message),
  })
  const submit = () => {
    const values = [
      Number(retention) * 3600,
      Number(points),
      Number(storage) * GiB,
      Number(work) * GiB,
    ]
    if (enabled && values.some((v) => !Number.isSafeInteger(v) || v <= 0)) {
      toast.error('Enter positive limits in the fields below')
      return
    }
    save.mutate({
      ...settings.policy,
      enabled,
      beforeRiskyAction: beforeAction,
      required: beforeAction && required,
      intervalSeconds: interval,
      retentionSeconds: String(values[0]),
      maxRecoveryPoints: values[1],
      maxStoredBytes: String(values[2]),
      maxWorkBytes: String(values[3]),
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
          disabled={!settings.captureEnabled && !enabled}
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
        {(
          [
            ['Retention (hours)', retention, setRetention],
            ['Maximum recovery points', points, setPoints],
            ['Stored storage ceiling (GiB)', storage, setStorage],
            ['Monthly scan ceiling (GiB)', work, setWork],
          ] as const
        ).map(([label, value, change], i) => (
          <div key={label}>
            <Label htmlFor={`backup-limit-${i}`}>{label}</Label>
            <Input
              id={`backup-limit-${i}`}
              type="number"
              min="0"
              value={value}
              onChange={(e) => change(e.target.value)}
            />
          </div>
        ))}
      </div>
      <p className="text-xs opacity-60">
        Schedules target an interval, not a recovery guarantee. A stopped
        source, quota limit, or failed capture can leave protection behind
        schedule. Full-disk scanning counts toward the internal scan ceiling
        even when few chunks change.
      </p>
      {minimum > 0 && (
        <div className="space-y-2 text-sm">
          <label className="flex gap-2">
            <input
              type="checkbox"
              checked={beforeAction}
              onChange={(e) => setBeforeAction(e.target.checked)}
            />
            Capture before actions wrapped with the SDK backup-policy helper
          </label>
          {beforeAction && (
            <label className="flex gap-2">
              <input
                type="checkbox"
                checked={required}
                onChange={(e) => setRequired(e.target.checked)}
              />
              Block the wrapped action if protection fails
            </label>
          )}
          <p className="text-xs opacity-60">
            This applies to explicit SDK hooks. Shell commands are not
            automatically intercepted.
          </p>
        </div>
      )}
      {settings.lastPolicyError && (
        <p role="alert" className="text-sm text-amber-400">
          Last scheduled protection failed or was skipped. Check the source state and policy
          limits.
        </p>
      )}
      <Button variant="outline" disabled={save.isPending} onClick={submit}>
        Save policy
      </Button>
    </section>
  )
}
