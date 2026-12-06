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
import { SETTINGS_LINK, SettingsGroup, SettingsRow, SettingsSelect } from './settings-rows'

const { Button, Input } = ui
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

export function BackupsGroup() {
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
  if (!id || !recoveryAvailable(settings.data)) return null
  const nameField = (forkEnabled || restoreEnabled) && canEdit
  return (
    <SettingsGroup
      id="backups"
      title="Backups"
      hint="Copies of this sandbox's files and installed tools that you can restore from."
      action={captureEnabled && canEdit && (
        <Button
          size="sm"
          variant="outline"
          disabled={busy || !running}
          title={running ? undefined : 'Start the sandbox to back it up.'}
          onClick={() => action.mutate({ kind: 'capture' })}
        >
          Back up now
        </Button>
      )}
    >
      {current && (
        <SettingsRow label="Progress" wide>
          <span role="status">
            {operationMessage({ ...current, kind: current.kind || operation?.kind })}
            {current.sandboxId && current.sandboxId !== id && (
              <Link
                className={`ml-3 ${SETTINGS_LINK}`}
                to="/deployments/sandboxes/$sandboxId"
                params={{ sandboxId: current.sandboxId }}
              >
                Open the new sandbox
              </Link>
            )}
            {job.error && (
              <span className="ml-2 text-danger">
                Couldn't check its progress. It may still finish.
              </span>
            )}
          </span>
        </SettingsRow>
      )}
      {settings.data && (captureEnabled || settings.data.policy?.enabled) && (
        <PolicyRows
          key={id}
          id={id}
          settings={settings.data}
          canEdit={canEdit}
          onSaved={() =>
            cache.invalidateQueries({ queryKey: ['sandbox-backup-settings'] })
          }
        />
      )}
      {nameField && (
        <SettingsRow
          label={<label htmlFor={`recovery-name-${id}`}>New sandbox name</label>}
          note="Used when you fork or restore into a new sandbox. Leave empty for a generated name."
        >
          <Input
            id={`recovery-name-${id}`}
            placeholder="Optional"
            className="h-8 text-[13px]"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </SettingsRow>
      )}
      {forkEnabled && canEdit && (
        <SettingsRow
          label="Fork"
          wide
          action={
            <Button
              size="sm"
              variant="outline"
              disabled={busy || !running}
              title={running ? undefined : 'Start the sandbox to fork it.'}
              onClick={() => action.mutate({ kind: 'fork' })}
            >
              Fork
            </Button>
          }
        >
          <span className="text-brand-main-400">
            Copies its files into a new sandbox with networking off. Processes start fresh; memory and external volumes are not copied.
          </span>
        </SettingsRow>
      )}
      {points.isLoading ? (
        <SettingsRow label="Recovery points" wide><span className="text-brand-main-400">Loading…</span></SettingsRow>
      ) : points.error ? (
        <SettingsRow label="Recovery points" wide>
          <span role="alert" className="text-danger">Couldn't load recovery points. Try again in a moment.</span>
        </SettingsRow>
      ) : !points.data?.length ? (
        <SettingsRow label="Recovery points" wide><span className="text-brand-main-400">None yet.</span></SettingsRow>
      ) : (
        points.data.map((point, index) => (
          <SettingsRow
            key={point.id}
            label={index === 0 ? 'Recovery points' : undefined}
            note={
              <span title={point.id}>
                {bytes(point.logicalBytes)}, kept until {new Date(point.expiresAt).toLocaleString()}
                {allSources && point.sourceSandboxId !== id && <>, from {point.sourceSandboxId}</>}
              </span>
            }
            action={
              <>
                {canEdit && restoreEnabled && (
                  <button
                    type="button"
                    className={SETTINGS_LINK}
                    disabled={busy}
                    onClick={() => action.mutate({ kind: 'restore', checkpoint: point.id })}
                  >
                    Restore to new sandbox
                  </button>
                )}
                {canDelete && (
                  <button
                    type="button"
                    className={SETTINGS_LINK}
                    disabled={remove.isPending}
                    onClick={() => setDeleting(point.id)}
                  >
                    Delete
                  </button>
                )}
              </>
            }
          >
            {new Date(point.createdAt).toLocaleString()}
          </SettingsRow>
        ))
      )}
      <SettingsRow wide>
        <label className="flex items-center gap-2 text-brand-main-300">
          <input
            type="checkbox"
            checked={allSources}
            onChange={(e) => setAllSources(e.target.checked)}
          />
          Include recovery points from other sandboxes, including deleted ones
        </label>
      </SettingsRow>
      {estimate.data && !estimate.data.shadow && (
        <SettingsRow label="This month" note="New sandboxes made from a recovery point are billed for compute like any other.">
          {usd(estimate.data.chargeUsd)}
        </SettingsRow>
      )}
      <ConsoleConfirm
        open={!!deleting}
        title="Delete this recovery point?"
        description="You won't be able to restore from it again. This can't be undone."
        confirmLabel="Delete recovery point"
        pending={remove.isPending}
        onCancel={() => setDeleting(undefined)}
        onConfirm={() => deleting && remove.mutate(deleting)}
      />
    </SettingsGroup>
  )
}

type Cadence = 'off' | '0' | '3600' | '86400'

function PolicyRows({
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
  const savedCadence: Cadence = settings.policy?.enabled
    ? (String(settings.policy?.intervalSeconds ?? 0) as Cadence)
    : 'off'
  const savedHours = String(
    Number(settings.policy?.retentionSeconds || settings.maxRetentionSeconds) / 3600,
  )
  const [cadence, setCadence] = useState<Cadence>(savedCadence)
  const [retention, setRetention] = useState(savedHours)
  const dirty = cadence !== savedCadence || retention !== savedHours
  const save = useMutation({
    mutationFn: (policy: BackupPolicy) => sandboxRecovery.policy(id, policy),
    onSuccess: () => {
      toast.success('Backup schedule saved')
      onSaved()
    },
    onError: (error: Error) => toast.error(error.message),
  })
  const enabled = cadence !== 'off'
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
      intervalSeconds: enabled ? cadence : String(settings.policy?.intervalSeconds ?? 0),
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
  const options: { value: Cadence; label: string }[] = [
    { value: 'off', label: 'Off' },
    { value: '0', label: 'Only when I back up' },
    ...(minimum > 0 && minimum <= 86400 ? [{ value: '86400' as const, label: 'Daily' }] : []),
    ...(minimum > 0 && minimum <= 3600 ? [{ value: '3600' as const, label: 'Hourly' }] : []),
  ]
  // A saved cadence this plan no longer offers stays visible rather than
  // silently reading as another one.
  if (!options.some((option) => option.value === cadence)) {
    options.push({ value: cadence, label: `Every ${Number(cadence) / 3600} hours` })
  }
  const saveButton = canEdit && dirty && (
    <Button size="sm" disabled={save.isPending} onClick={submit}>
      {save.isPending ? 'Saving…' : 'Save'}
    </Button>
  )
  return (
    <>
      <SettingsRow
        label="Schedule"
        note={
          settings.lastPolicyError ? (
            <span role="alert" className="text-warning">
              The last scheduled backup wasn't made. Check that the sandbox is running.
            </span>
          ) : cadence === 'off' ? (
            'Nothing is backed up on a schedule. Back up now still works.'
          ) : (
            'Schedules aim for an interval, not a guarantee. A stopped sandbox is not backed up.'
          )
        }
      >
        <SettingsSelect
          label="Backup schedule"
          value={cadence}
          options={options}
          onChange={setCadence}
          disabled={!canEdit || (!settings.captureEnabled && !settings.policy?.enabled)}
        />
      </SettingsRow>
      {enabled && (
        <SettingsRow
          label={<label htmlFor={`backup-retention-${id}`}>Keep for</label>}
          note="Older recovery points are removed on their own."
          action={saveButton}
        >
          <div className="relative">
            <Input
              id={`backup-retention-${id}`}
              type="number"
              min="1"
              step="1"
              value={retention}
              disabled={!canEdit}
              onChange={(e) => setRetention(e.target.value)}
              className="h-8 pr-14 text-[13px]"
            />
            <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-[13px] text-brand-main-400">hours</span>
          </div>
        </SettingsRow>
      )}
      {!enabled && saveButton && <SettingsRow wide action={saveButton} />}
    </>
  )
}
