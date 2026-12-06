import { useEffect, useState } from 'react'
import { Link, useLocation, useNavigate } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { Bot, TriangleAlert } from 'lucide-react'
import {
  useRecoverSandbox,
  useRecreateSandbox,
  useReviveSandbox,
  useSandboxMachines,
  useUpdateSandboxAutoIntervals,
} from '@/hooks/deployments/use-sandbox'
import { useAgent } from '@/hooks/deployments/use-agents'
import { usePermissions } from '@/hooks/auth/use-permissions'
import type { SandboxInstance } from '@/server/sandbox'
import { replayMask } from '@/lib/replay-privacy'
import { useActiveInstance } from './sandbox-context'
import { isSandboxError, isSandboxRunning, isSandboxStopped } from './lifecycle'
import { errorSentence, exactTime, keptByAgent, sandboxSpec, sandboxTitle, sizeName, specWords, timeAgo } from './sandbox-model'
import { ConsoleConfirm } from './console-panel'
import { intervalConsequence, intervalOptions, type IntervalKind } from './lifecycle-presets'
import { SandboxQuestions, useSandboxQuestion } from './sandbox-row-menu'
import { SSHGroup } from './ssh-access'
import { BackupsGroup, recoveryAvailable, useRecoverySettings } from './recovery-tab'
import { SETTINGS_LINK, SettingsGroup, SettingsRow, SettingsSelect } from './settings-rows'

const { Button } = ui

// Settings for one sandbox, as one page of rows: what it is, what happens
// when nobody uses it, how to reach it, its backups, the actions that cannot
// be undone, and the identifiers support asks for. Lifecycle changes save as
// they are made; the few fields that need typing get their own Save.

export function SandboxSettingsPage() {
  const { instance, loading } = useActiveInstance()
  const recovery = useRecoverySettings(instance?.id, instance?.tenantId)
  if (!instance) {
    if (loading) return null
    return <p className="p-4 text-[13px] text-brand-main-400">Sandbox not found.</p>
  }
  const backups = recoveryAvailable(recovery.data)
  return <SettingsBody instance={instance} backups={backups} />
}

/** Old links name sections that moved; they land on the closest one here. */
const MOVED_SECTIONS: Record<string, string> = { recovery: 'backups', overview: 'general' }

function SettingsBody({ instance, backups }: { instance: SandboxInstance; backups: boolean }) {
  const hash = useLocation({ select: (location) => location.hash })
  // The page is one scroll, so a section in the address is scrolled to once it renders.
  useEffect(() => {
    const id = MOVED_SECTIONS[hash] ?? hash
    if (id) document.getElementById(id)?.scrollIntoView({ block: 'start' })
  }, [hash, backups])
  const groups = [
    { id: 'general', title: 'General' },
    { id: 'lifecycle', title: 'Lifecycle' },
    { id: 'ssh', title: 'SSH access' },
    ...(backups ? [{ id: 'backups', title: 'Backups' }] : []),
    { id: 'danger', title: 'Danger zone' },
    { id: 'troubleshooting', title: 'Troubleshooting' },
  ]
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="min-h-0 flex-1 overflow-auto pb-8">
        <ProblemBand instance={instance} />
        <GeneralGroup instance={instance} />
        <LifecycleGroup instance={instance} />
        <SSHGroup sandboxId={instance.id} running={isSandboxRunning(instance)} />
        {backups && <BackupsGroup />}
        <DangerGroup instance={instance} />
        <TroubleshootingGroup instance={instance} />
      </div>
      <nav aria-label="Jump to" className="flex h-9 shrink-0 items-center gap-2 overflow-x-auto whitespace-nowrap border-t border-[var(--es-edge)] px-4 text-xs text-brand-main-400">
        <span>Jump to</span>
        {groups.map((group, index) => (
          <span key={group.id} className="flex items-center gap-2">
            {index > 0 && <span aria-hidden="true">·</span>}
            <a href={`#${group.id}`} className="text-brand-main-200 hover:text-brand-main-50">{group.title}</a>
          </span>
        ))}
        <span className="flex-1" />
        <span className="hidden md:inline">Lifecycle changes save as you make them</span>
      </nav>
    </div>
  )
}

// ─── Problem band ───────────────────────────────────────────────────

/** Why the sandbox is not running, when something went wrong, with the one action that helps. */
export function ProblemBand({ instance }: { instance: SandboxInstance }) {
  const recover = useRecoverSandbox()
  const start = useReviveSandbox()
  const canEdit = usePermissions().can('resource:edit')
  const failed = isSandboxError(instance)
  const stoppedWithReason = isSandboxStopped(instance) && !!instance.errorReason
  if (!failed && !stoppedWithReason) return null
  const busy = recover.isPending || start.isPending
  const title = failed ? 'This sandbox stopped unexpectedly' : 'This sandbox stopped because something went wrong'
  return (
    <div role="alert" className="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-[var(--es-edge)] bg-danger-surface px-4 py-3">
      <span className="grid size-7 shrink-0 place-items-center rounded-md border border-danger-border text-danger">
        <TriangleAlert aria-hidden="true" className="size-3.5" />
      </span>
      <div className="min-w-0 flex-1">
        <p className="text-[13px] font-medium text-brand-main-50">{title}</p>
        <p className="text-[13px] text-brand-main-300">{errorSentence(instance.errorReason)}{failed ? '' : ' Files in /workspace are kept; anything that was running has ended.'}</p>
      </div>
      <Link to="/deployments/sandboxes/$sandboxId/activity" params={{ sandboxId: instance.id }} className={SETTINGS_LINK}>
        See what happened
      </Link>
      {canEdit && (
        <Button
          size="sm"
          variant="outline"
          disabled={busy}
          onClick={() =>
            failed
              ? recover.mutate(instance.id, { onSuccess: () => toast.success('Recovery started'), onError: (e) => toast.error(e.message) })
              : start.mutate(instance.id, { onSuccess: () => toast.success('Start requested'), onError: (e) => toast.error(e.message) })
          }
        >
          <Iconify.Icon icon={failed ? 'lucide:rotate-cw' : 'lucide:play'} className="size-3.5" />
          {failed ? 'Recover' : 'Start'}
        </Button>
      )}
    </div>
  )
}

// ─── General ────────────────────────────────────────────────────────

function GeneralGroup({ instance }: { instance: SandboxInstance }) {
  const { data: catalog } = useSandboxMachines()
  const spec = sandboxSpec(instance)
  const size = sizeName(spec, catalog?.sizes ?? [])
  const words = specWords(spec, true)
  return (
    <SettingsGroup id="general" title="General" hint="What this sandbox is.">
      <SettingsRow label="Name" note={instance.shortCode && instance.shortCode !== instance.name ? <>Short code <span className="font-mono">{instance.shortCode}</span></> : undefined}>
        <span {...replayMask} className="font-mono">{sandboxTitle(instance)}</span>
      </SettingsRow>
      <SettingsRow label="Image" note="Chosen when the sandbox was created. To use another image, create a new sandbox.">
        <span className="break-all font-mono">{instance.image || 'Unknown'}</span>
      </SettingsRow>
      <SettingsRow label="Size" note={size ? words : undefined}>
        {size ? <span className="capitalize">{size}</span> : words || <span className="text-brand-main-400">Not recorded</span>}
      </SettingsRow>
      <SettingsRow label="Created" note={timeAgo(instance.createdAt)}>
        {exactTime(instance.createdAt) || <span className="text-brand-main-400">Unknown</span>}
      </SettingsRow>
      {instance.agentId && <OwnerRow agentId={instance.agentId} />}
      {Object.keys(instance.labels ?? {}).length > 0 && (
        <SettingsRow label="Labels" wide>
          <span className="flex flex-wrap gap-1">
            {Object.entries(instance.labels ?? {}).map(([key, value]) => (
              <span key={key} className="rounded bg-[var(--es-control-bg)] px-1.5 py-0.5 font-mono text-xs text-brand-main-200">
                {key}={value}
              </span>
            ))}
          </span>
        </SettingsRow>
      )}
    </SettingsGroup>
  )
}

function OwnerRow({ agentId }: { agentId: string }) {
  const agent = useAgent(agentId)
  return (
    <SettingsRow
      label="Owner"
      note="This agent created the sandbox and keeps it between its runs."
      action={
        <Link to="/deployments/agents/$agentId/settings" params={{ agentId }} className={SETTINGS_LINK}>
          Open agent
        </Link>
      }
    >
      <span className="inline-flex h-6 items-center gap-1.5 rounded-md bg-[var(--es-control-bg)] px-2 font-medium text-brand-main-100">
        <Bot className="size-3.5" aria-hidden="true" />
        {agent.data?.name || 'Agent'}
      </span>
    </SettingsRow>
  )
}

// ─── Lifecycle ──────────────────────────────────────────────────────

const INTERVAL_FIELDS = {
  stop: 'autoStopInterval',
  archive: 'autoArchiveInterval',
  delete: 'autoDeleteInterval',
} as const

function LifecycleGroup({ instance }: { instance: SandboxInstance }) {
  const canEdit = usePermissions().can('resource:edit')
  const update = useUpdateSandboxAutoIntervals()
  // The value being saved, shown until the sandbox reloads with it.
  const [pending, setPending] = useState<Partial<Record<IntervalKind, number>>>({})
  // Auto-delete can remove the sandbox and its files, so it asks first.
  const [confirmDelete, setConfirmDelete] = useState<number>()
  useEffect(() => {
    setPending((prev) => {
      const next = { ...prev }
      for (const kind of Object.keys(prev) as IntervalKind[]) {
        if (instance[INTERVAL_FIELDS[kind]] === prev[kind]) delete next[kind]
      }
      return next
    })
  }, [instance])
  const save = (kind: IntervalKind, minutes: number) => {
    const field = INTERVAL_FIELDS[kind]
    if (instance[field] === minutes) return
    setPending((prev) => ({ ...prev, [kind]: minutes }))
    update.mutate(
      { sandboxId: instance.id, [field]: minutes },
      {
        onSuccess: () => toast.success('Saved'),
        onError: (e) => {
          toast.error(`Couldn't save: ${e.message}`)
          setPending((prev) => {
            const next = { ...prev }
            delete next[kind]
            return next
          })
        },
      },
    )
  }
  const choose = (kind: IntervalKind, minutes: number) => {
    if (kind === 'delete' && minutes >= 0 && instance.autoDeleteInterval !== minutes) setConfirmDelete(minutes)
    else save(kind, minutes)
  }
  const agentKept = keptByAgent(instance)
  const row = (kind: IntervalKind, label: string) => {
    const current = pending[kind] ?? instance[INTERVAL_FIELDS[kind]]
    const options = intervalOptions(kind, current)
    let note = intervalConsequence(kind, current)
    if (kind === 'stop' && agentKept) {
      note = current === undefined
        ? 'Its agent decides when it stops. Pick a value to set one yourself.'
        : `${note} It never stops while its agent is working.`
    }
    return (
      <SettingsRow label={label} note={note}>
        <SettingsSelect
          label={label}
          value={current === undefined ? undefined : String(current)}
          placeholder={kind === 'stop' && agentKept ? 'Set by its agent' : 'Default'}
          options={options.map((option) => ({ value: String(option.minutes), label: option.label }))}
          onChange={(value) => choose(kind, Number(value))}
          disabled={!canEdit || update.isPending}
          title={canEdit ? undefined : 'Your role can view these settings but not change them.'}
        />
      </SettingsRow>
    )
  }
  return (
    <SettingsGroup id="lifecycle" title="Lifecycle" hint="What happens when nobody is using it. Idle means no shell input, commands or preview traffic.">
      {row('stop', 'Auto-stop')}
      {row('archive', 'Auto-archive')}
      {row('delete', 'Auto-delete')}
      <ConsoleConfirm
        open={confirmDelete !== undefined}
        title="Delete this sandbox automatically?"
        description={confirmDelete === undefined ? '' : `${intervalConsequence('delete', confirmDelete)} Its files can't be brought back.`}
        confirmLabel="Turn on auto-delete"
        pending={update.isPending}
        onCancel={() => setConfirmDelete(undefined)}
        onConfirm={() => {
          if (confirmDelete !== undefined) save('delete', confirmDelete)
          setConfirmDelete(undefined)
        }}
      />
    </SettingsGroup>
  )
}

// ─── Danger zone ────────────────────────────────────────────────────

function DangerGroup({ instance }: { instance: SandboxInstance }) {
  const navigate = useNavigate()
  const { can } = usePermissions()
  const recreate = useRecreateSandbox()
  const { question, ask, close } = useSandboxQuestion()
  const destroyed = ['terminated', 'deleted'].includes(instance.lifecycleState ?? '')
  const canCreate = can('resource:create')
  const canDelete = can('resource:delete')
  if (!canCreate && (!canDelete || destroyed)) return null
  return (
    <SettingsGroup id="danger" title="Danger zone" hint="Think before you press these.">
      {canCreate && (
        <SettingsRow
          label="Recreate"
          wide
          action={
            <Button
              size="sm"
              variant="outline"
              disabled={recreate.isPending}
              onClick={() =>
                recreate.mutate(
                  { sandboxId: instance.id },
                  {
                    onSuccess: (created) => void navigate({ to: '/deployments/sandboxes/$sandboxId', params: { sandboxId: created.id } }),
                    onError: (e) => toast.error(e.message),
                  },
                )
              }
            >
              {recreate.isPending ? 'Recreating…' : 'Recreate'}
            </Button>
          }
        >
          <span className="text-brand-main-400">Makes a new, empty sandbox with the same image, size and settings. This one is left as it is.</span>
        </SettingsRow>
      )}
      {canDelete && !destroyed && (
        <SettingsRow
          label="Delete"
          wide
          action={
            <Button size="sm" variant="outline" className="text-danger" onClick={() => ask({ kind: 'delete', instance })}>
              Delete sandbox
            </Button>
          }
        >
          <span className="text-brand-main-400">Removes the sandbox, its files and its SSH tokens. Recovery points stay until they expire.</span>
        </SettingsRow>
      )}
      <SandboxQuestions question={question} onClose={close} onDeleted={() => void navigate({ to: '/deployments/sandboxes' })} />
    </SettingsGroup>
  )
}

// ─── Troubleshooting ────────────────────────────────────────────────

function TroubleshootingGroup({ instance }: { instance: SandboxInstance }) {
  const [open, setOpen] = useState(false)
  const ids: [string, string | undefined][] = [
    ['Sandbox ID', instance.id],
    ['Session ID', instance.sessionId],
    ['Container ID', instance.containerId],
    ['Lifecycle state', instance.lifecycleState || instance.status],
    ['Desired state', instance.desiredState],
  ]
}
