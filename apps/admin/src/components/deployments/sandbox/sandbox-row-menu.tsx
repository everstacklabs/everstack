/**
 * What can be done to one sandbox from a list row: the one action that
 * matters for its state (Stop, Start, Recover) sits in the row, the rest is
 * behind "...". Deleting asks first.
 *
 * The questions live here too, so the list and the sandbox page ask them in
 * the same words.
 */
import { useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { Square } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import {
  useArchiveSandbox,
  useDestroySandbox,
  useRecoverSandbox,
  useRecreateSandbox,
  useReviveSandbox,
  useStopSandbox,
  useTerminateSandbox,
} from '@/hooks/deployments/use-sandbox'
import { OverflowMenu, QuietIconButton, type OverflowAction } from '@/components/layout/shell/toolbar-controls'
import { cleanErrorMessage } from '@/lib/feature-gate-error'
import { replayMask } from '@/lib/replay-privacy'
import type { SandboxInstance } from '@/server/sandbox'
import { workspaceNeedsReview } from './continuity'
import { phaseIsRunning, phaseIsStopped } from './lifecycle'
import { phaseIsBusy, sandboxPhase, sandboxTitle } from './sandbox-model'
import { PHRASE } from './status-line'

const {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} = ui

/** A question waiting for an answer: delete this sandbox, or erase its record. */
export type SandboxQuestion = { kind: 'delete' | 'erase'; instance: SandboxInstance }

const failed = (error: unknown) => toast.error(cleanErrorMessage(error) || 'That did not work. Try again.')

/**
 * The delete and erase questions. One of these per page; rows hand it the
 * sandbox they are asking about.
 */
export function SandboxQuestions({
  question,
  onClose,
  onDeleted,
}: {
  question: SandboxQuestion | null
  onClose: () => void
  /** After a sandbox is deleted, for a page that should leave it. */
  onDeleted?: (instance: SandboxInstance) => void
}) {
  const terminate = useTerminateSandbox()
  const destroy = useDestroySandbox()
  const pending = terminate.isPending || destroy.isPending
  const instance = question?.instance
  const name = sandboxTitle(instance)
  const erase = question?.kind === 'erase'

  const confirm = () => {
    if (!instance) return
    if (erase) {
      // The record is erased by its session; a row without one has nothing left to erase.
      if (!instance.sessionId) return onClose()
      destroy.mutate(instance.sessionId, {
        onSuccess: () => {
          toast.success('Removed from the list')
          onClose()
        },
        onError: failed,
      })
      return
    }
    terminate.mutate(instance.id, {
      onSuccess: () => {
        toast.success('Sandbox deleted')
        onClose()
        onDeleted?.(instance)
      },
      onError: failed,
    })
  }

  return (
    <AlertDialog open={!!question} onOpenChange={(open) => !open && !pending && onClose()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>
            {erase ? 'Remove ' : 'Delete '}
            <span {...replayMask}>{name}</span>
            {erase ? ' from the list?' : '?'}
          </AlertDialogTitle>
          <AlertDialogDescription>
            {erase
              ? 'Its record, logs and activity history are erased. This cannot be undone.'
              : 'Its machine is shut down and its files and shells are removed. Its activity and usage stay in the record.'}
            {!erase && instance?.agentId && ' An agent keeps this sandbox, so that agent stops running too. The agent itself is not deleted.'}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}>Cancel</AlertDialogCancel>
          {/* A plain button, so the dialog stays open until the request settles
              and a failure leaves the choice on screen. */}
          <Button variant="destructive" disabled={pending} onClick={confirm}>
            {erase ? (pending ? 'Removing' : 'Remove') : pending ? 'Deleting' : 'Delete sandbox'}
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

/** One page's question state: `ask` opens it, the returned props drive SandboxQuestions. */
export function useSandboxQuestion() {
  const [question, setQuestion] = useState<SandboxQuestion | null>(null)
  return { question, ask: setQuestion, close: () => setQuestion(null) }
}

/**
 * A row's actions. The state's own action is always on screen; the icon
 * buttons show on hover, on keyboard focus, and always where there is no
 * hover (touch).
 */
export function SandboxRowActions({
  instance,
  canCreate,
  onAsk,
}: {
  instance: SandboxInstance
  /** The viewer may create sandboxes, so Recreate and "New from this one" are offered. */
  canCreate: boolean
  onAsk: (question: SandboxQuestion) => void
}) {
  const navigate = useNavigate()
  const start = useReviveSandbox()
  const stop = useStopSandbox()
  const recover = useRecoverSandbox()
  const recreate = useRecreateSandbox()
  const archive = useArchiveSandbox()
  const phase = sandboxPhase(instance)
  const id = instance.id
  const review = workspaceNeedsReview(instance)

  // Nothing to press while it is on its way somewhere.
  if (phaseIsBusy(phase) || phase === 'unknown') return null

  const working = [start, stop, recover, recreate, archive].some((m) => m.isPending)
  const run = (mutation: { mutate: (id: string, opts: { onError: (e: unknown) => void }) => void }) =>
    mutation.mutate(id, { onError: failed })
  const open = (to: '/deployments/sandboxes/$sandboxId' | '/deployments/sandboxes/$sandboxId/automations' | '/deployments/sandboxes/$sandboxId/activity' | '/deployments/sandboxes/$sandboxId/settings') =>
    void navigate({ to, params: { sandboxId: id } })

  const actions: Array<OverflowAction | 'separator'> = []
  if (phase !== 'deleted') {
    actions.push({ key: 'open', label: phaseIsRunning(phase) ? 'Open console' : 'Open', onSelect: () => open('/deployments/sandboxes/$sandboxId') })
    actions.push({ key: 'automations', label: 'Automations', onSelect: () => open('/deployments/sandboxes/$sandboxId/automations') })
    actions.push({ key: 'activity', label: 'Activity', onSelect: () => open('/deployments/sandboxes/$sandboxId/activity') })
    actions.push({ key: 'settings', label: 'Settings', onSelect: () => open('/deployments/sandboxes/$sandboxId/settings') })
    if (phaseIsRunning(phase)) {
      actions.push({
        key: 'ssh',
        label: 'SSH access',
        onSelect: () => void navigate({ to: '/deployments/sandboxes/$sandboxId/settings', params: { sandboxId: id }, hash: 'ssh' }),
      })
    }
    actions.push('separator')
  }
  if (phaseIsStopped(phase)) actions.push({ key: 'archive', label: 'Archive', onSelect: () => run(archive) })
  if (phase === 'error' && canCreate && !review) {
    actions.push({
      key: 'recreate',
      label: 'Recreate',
      onSelect: () => recreate.mutate({ sandboxId: id }, { onError: failed }),
    })
  }
  if (phase === 'deleted' && canCreate) {
    actions.push({
      key: 'recreate',
      label: 'Create it again',
      onSelect: () =>
        recreate.mutate(
          { sandboxId: id },
          {
            onSuccess: (created) =>
              void navigate({ to: '/deployments/sandboxes/$sandboxId', params: { sandboxId: created.id } }),
            onError: failed,
          },
        ),
    })
  }
  if (phase !== 'deleted' && canCreate && !instance.agentId) {
    actions.push({
      key: 'copy',
      label: 'New sandbox like this one',
      onSelect: () => void navigate({ to: '/deployments/sandboxes/new', search: { from: id } }),
    })
  }
  actions.push('separator')
  actions.push(
    phase === 'deleted'
      ? { key: 'erase', label: 'Remove from the list', onSelect: () => onAsk({ kind: 'erase', instance }) }
      : { key: 'delete', label: 'Delete', onSelect: () => onAsk({ kind: 'delete', instance }) },
  )

  return (
    // The row opens the sandbox on click; its controls must not.
    <div className="flex items-center justify-end gap-2" onClick={(event) => event.stopPropagation()}>
      {review && phase === 'error' && (
        <button type="button" className={PHRASE} onClick={() => open('/deployments/sandboxes/$sandboxId')}>Review</button>
      )}
      {!review && phase === 'error' && (
        <button type="button" className={PHRASE} disabled={working} onClick={() => run(recover)}>
          Recover
        </button>
      )}
      {(phaseIsStopped(phase) || phase === 'archived') && (
        <button type="button" className={PHRASE} disabled={working} onClick={() => run(start)}>
          {phase === 'sleeping' ? 'Wake' : phase === 'archived' ? 'Restore' : 'Start'}
        </button>
      )}
      <div className="flex items-center gap-0.5 opacity-0 transition-opacity focus-within:opacity-100 group-hover:opacity-100 has-[[data-state=open]]:opacity-100 [@media(hover:none)]:opacity-100">
        {phaseIsRunning(phase) && (
          <QuietIconButton
            label="Stop sandbox"
            icon={<Square aria-hidden className="size-3.5" />}
            disabled={working}
            onClick={() => run(stop)}
          />
        )}
        <OverflowMenu actions={actions} label="More sandbox actions" />
      </div>
    </div>
  )
}
