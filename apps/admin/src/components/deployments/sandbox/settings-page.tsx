import { useEffect, useState } from 'react'
import { Link, useLocation, useNavigate } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { Box, TriangleAlert } from 'lucide-react'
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
import { continuityFacts, workspaceNeedsReview } from './continuity'
import { SavedSize } from './saved-size'
import { ContinuityPanel } from './continuity-panel'
import { isSandboxError, isSandboxRunning, isSandboxStopped } from './lifecycle'
import { errorSentence, exactTime, keptByAgent, phaseIsBusy, phaseLabel, sandboxPhase, sandboxSpec, sandboxTitle, sizeName, specWords, timeAgo } from './sandbox-model'
import { ConsoleConfirm } from './console-panel'
import { durationLabel, intervalConsequence, intervalOptions, type IntervalKind } from './lifecycle-presets'
import { SandboxQuestions, useSandboxQuestion } from './sandbox-row-menu'
import { AccessSettings } from './access-settings'
import { SSHCard } from './ssh-access'
import { BackupsCard, recoveryAvailable, useRecoverySettings } from './recovery-tab'
import { CARD, SETTINGS_LINK, SettingsCard, SettingsRow, SettingsSelect } from './settings-rows'

const { Button } = ui

// Settings for one sandbox: a summary of what it is, then a card per area
// (idle, SSH, backups, the actions that can't be undone). Each card opens
// with its state in a few words; lists and longer forms open in dialogs.
// Lifecycle changes save as they are made.

export function SandboxSettingsPage() {
  const { instance, loading } = useActiveInstance()
  const recovery = useRecoverySettings(instance?.id, instance?.tenantId)
  if (!instance) {
    if (loading) return null
    return <p className="p-6 text-[13px] text-brand-main-400">Sandbox not found.</p>
  }
  return <SettingsBody instance={instance} backups={recoveryAvailable(recovery.data)} />
}

/** Old links name sections that moved or merged; they land on the closest card. */
const MOVED_SECTIONS: Record<string, string> = { recovery: 'backups', overview: 'summary', general: 'summary', lifecycle: 'idle', troubleshooting: 'summary' }

function SettingsBody({ instance, backups }: { instance: SandboxInstance; backups: boolean }) {
  const hash = useLocation({ select: (location) => location.hash })
  useEffect(() => {
    const id = MOVED_SECTIONS[hash] ?? hash
    if (id) document.getElementById(id)?.scrollIntoView({ block: 'start' })
  }, [hash, backups])
  return (
    <div className="min-h-0 flex-1 overflow-auto">
      <ProblemBand instance={instance} />
      <div className="space-y-7 p-4 pb-10 md:p-6">
        <SummaryCard instance={instance} />
        <div className="grid min-w-0 grid-cols-1 gap-7 xl:grid-cols-2">
          <IdleCard instance={instance} />
          <SSHCard sandboxId={instance.id} running={isSandboxRunning(instance)} />
          {instance.backend === 'isolated' && <AccessSettings key={instance.id} instance={instance} />}
          {backups && <BackupsCard />}
          <DangerCard instance={instance} />
        </div>
      </div>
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
  const review = workspaceNeedsReview(instance)
  const busy = recover.isPending || start.isPending
  const title = failed ? 'This sandbox stopped unexpectedly' : 'This sandbox stopped because something went wrong'
  return (
    <div role="alert" className="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-[var(--es-edge)] bg-danger-surface px-4 py-3">
      <span className="grid size-7 shrink-0 place-items-center rounded-md border border-danger-border text-danger">
        <TriangleAlert aria-hidden="true" className="size-3.5" />
      </span>
      <div className="min-w-0 flex-1">
        <p className="text-[13px] font-medium text-brand-main-50">{title}</p>
        <p className="text-[13px] text-brand-main-300">{review ? continuityFacts(instance, false).alert : errorSentence(instance.errorReason)}</p>
      </div>
      <Link to="/deployments/sandboxes/$sandboxId/activity" params={{ sandboxId: instance.id }} className={SETTINGS_LINK}>
        See what happened
      </Link>
      {canEdit && !review && (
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

// ─── Summary ────────────────────────────────────────────────────────

function SummaryCard({ instance }: { instance: SandboxInstance }) {
  const { data: catalog } = useSandboxMachines()
  const canEdit = usePermissions().can('resource:edit')
  const spec = sandboxSpec(instance)
  const size = sizeName(spec, catalog?.sizes ?? [])
  const words = specWords(spec, true)
  const created = timeAgo(instance.createdAt)
  const facts = [
    instance.image,
    [size && size.charAt(0).toUpperCase() + size.slice(1), words].filter(Boolean).join(', '),
    created && `created ${created}`,
  ].filter(Boolean)
  const copyIds = () => {
    const text = [
      ['Sandbox ID', instance.id],
      ['Session ID', instance.sessionId],
      ['Container ID', instance.containerId],
      ['Lifecycle state', phaseLabel(sandboxPhase(instance))],
      ['Desired state', instance.desiredState],
    ].filter(([, value]) => value).map(([label, value]) => `${label}: ${value}`).join('\n')
    navigator.clipboard.writeText(text).then(() => toast.success('IDs copied'), () => toast.error("Couldn't copy"))
  }
  return (
    <section id="summary" aria-label="Summary" className={`${CARD} flex flex-wrap items-center gap-x-4 gap-y-3 p-4 max-sm:items-start`}>
      <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-[var(--es-control-bg)] text-brand-main-300">
        <Box className="size-4" aria-hidden="true" />
      </span>
      <div className="min-w-0 flex-[1_1_12rem] wrap-anywhere">
        <p {...replayMask} className="truncate text-[15px] max-sm:whitespace-normal font-medium text-brand-main-50">{sandboxTitle(instance)}</p>
        <p className="mt-0.5 text-xs text-brand-main-400" title={exactTime(instance.createdAt)}>
          {facts.join(' · ')}
          {instance.agentId && <> · owned by <OwnerLink agentId={instance.agentId} /></>}
        </p>
      </div>
      <button type="button" className={SETTINGS_LINK} onClick={copyIds}>Copy IDs for support</button>
      <ContinuityPanel instance={instance} />
      {canEdit && instance.resizeRevision && <SavedSize instance={instance} sizes={catalog?.sizes ?? []} />}
    </section>
  )
}

function OwnerLink({ agentId }: { agentId: string }) {
  const agent = useAgent(agentId)
  return (
    <Link to="/deployments/agents/$agentId/settings" params={{ agentId }} className="text-brand-main-200 underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50">
      {agent.data?.name || 'its agent'}
    </Link>
  )
}

// ─── Idle ───────────────────────────────────────────────────────────

const INTERVAL_FIELDS = {
  stop: 'autoStopInterval',
  archive: 'autoArchiveInterval',
  delete: 'autoDeleteInterval',
} as const

function IdleCard({ instance }: { instance: SandboxInstance }) {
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
  const value = (kind: IntervalKind) => pending[kind] ?? instance[INTERVAL_FIELDS[kind]]
  const agentKept = keptByAgent(instance)
  const stop = value('stop')
  const archive = value('archive')
  const headline = stop === undefined
    ? (agentKept ? 'Uses its agent’s idle policy' : 'Stops on the default idle time')
    : stop > 0 ? `Stops after ${durationLabel(stop)} idle` : 'Never stops on its own'
  let sub = intervalConsequence('stop', stop)
  if (agentKept) {
    sub = stop === undefined
      ? 'Its agent decides when it stops. Pick a time to set one yourself.'
      : `${sub} It never stops while its agent is working.`
  }
  const select = (kind: IntervalKind, label: string, placeholder?: string) => {
    const current = value(kind)
    return (
      <SettingsSelect
        label={label}
        value={current === undefined ? undefined : String(current)}
        placeholder={placeholder}
        options={intervalOptions(kind, current).map((option) => ({ value: String(option.minutes), label: option.label }))}
        onChange={(next) => choose(kind, Number(next))}
        disabled={!canEdit || update.isPending}
        title={canEdit ? undefined : 'Your role can view these settings but not change them.'}
      />
    )
  }
  return (
    <SettingsCard
      id="idle"
      title="When idle"
      info="Idle means no shell input, commands or preview traffic. Changes save as you make them."
      headline={headline}
      sub={sub}
    >
      <SettingsRow label="Stop when idle">{select('stop', 'Stop when idle', agentKept ? 'Set by its agent' : 'Default')}</SettingsRow>
      {/* Archiving is rarely set; it shows only when a sandbox has it on. */}
      {archive !== undefined && archive > 0 && <SettingsRow label="Archive when stopped">{select('archive', 'Archive when stopped')}</SettingsRow>}
      <SettingsRow label="Delete when unused" detail={value('delete') !== -1 ? intervalConsequence('delete', value('delete')) : undefined}>
        {select('delete', 'Delete when unused')}
      </SettingsRow>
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
    </SettingsCard>
  )
}

// ─── Danger zone ────────────────────────────────────────────────────

function DangerCard({ instance }: { instance: SandboxInstance }) {
  const navigate = useNavigate()
  const { can } = usePermissions()
  const recreate = useRecreateSandbox()
  const { question, ask, close } = useSandboxQuestion()
  const phase = sandboxPhase(instance)
  const destroyed = phase === 'deleted'
  if (phase === 'unknown' || phaseIsBusy(phase)) return null
  const canCreate = can('resource:create')
  const canDelete = can('resource:delete')
  if (!canCreate && (!canDelete || destroyed)) return null
  return (
    <SettingsCard id="danger" title="Danger zone">
      {canCreate && (
        <SettingsRow label="Recreate" detail="A new, empty sandbox with the same image, size and settings. This one stays as it is.">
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
        </SettingsRow>
      )}
      {canDelete && !destroyed && (
        <SettingsRow label="Delete sandbox" detail="Removes it, its files and its SSH tokens. Recovery points stay until they expire.">
          <Button size="sm" variant="outline" className="text-danger" onClick={() => ask({ kind: 'delete', instance })}>
            Delete
          </Button>
        </SettingsRow>
      )}
      <SandboxQuestions question={question} onClose={close} onDeleted={() => void navigate({ to: '/deployments/sandboxes' })} />
    </SettingsCard>
  )
}
