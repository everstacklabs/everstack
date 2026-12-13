import { useNavigate } from '@tanstack/react-router'
import { Button, DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger, toast } from '@everstack/ui/components'
import { Ellipsis, Play, Square } from 'lucide-react'
import { useArchiveSandbox, useRecoverSandbox, useReviveSandbox, useStopSandbox } from '@/hooks/deployments/use-sandbox'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { desktopEnabled } from './desktop-panel'
import { useSandboxContext } from './sandbox-context'
import { isSandboxError, isSandboxIntermediate, isSandboxRunning, isSandboxStopped } from './lifecycle'
import { sandboxPhase } from './sandbox-model'
import { workspaceNeedsReview } from './continuity'
import { StatePill } from './status-line'
import { SandboxQuestions, useSandboxQuestion } from './sandbox-row-menu'

export function SandboxActions({ sandboxId }: { sandboxId: string }) {
  const navigate = useNavigate()
  const canEdit = usePermissions().can('resource:edit')
  const { instances } = useSandboxContext()
  const inst = instances.find((item) => item.id === sandboxId)
  const start = useReviveSandbox()
  const stop = useStopSandbox()
  const recover = useRecoverSandbox()
  const archive = useArchiveSandbox()
  const { question, ask, close } = useSandboxQuestion()
  if (!inst) return null

  const running = isSandboxRunning(inst)
  const stopped = isSandboxStopped(inst)
  const phase = sandboxPhase(inst)
  const archived = phase === 'archived'
  const destroyed = phase === 'deleted'
  const verb = running ? 'Stop' : phase === 'sleeping' ? 'Wake' : archived ? 'Restore' : 'Start'
  const ActionIcon = running ? Square : Play
  const busy = isSandboxIntermediate(inst) || [start, stop, archive, recover].some((action) => action.isPending)
  const callbacks = (message: string) => ({
    onSuccess: () => toast.success(message),
    onError: (err: Error) => toast.error(err.message),
  })
  return (
    <div className="flex items-center gap-1">
      {/* The state in the same words the console and the list use. */}
      <StatePill phase={phase} className="mr-1 max-lg:px-1.5" />
      {(running || stopped || archived) && (
        <Button size="sm" variant={running ? 'outline' : 'default'} disabled={busy} aria-label={`${verb} sandbox`}
          onClick={() => running ? stop.mutate(sandboxId, callbacks('Stop requested')) : start.mutate(sandboxId, callbacks(`${verb} requested`))}>
          <ActionIcon aria-hidden className="size-3.5" />
          <span className="max-sm:hidden">{verb}</span>
        </Button>
      )}
      {!destroyed && phase !== 'unknown' && <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon" disabled={busy} className="size-8" aria-label="More sandbox actions"><Ellipsis aria-hidden className="size-4" /></Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {running && canEdit && desktopEnabled(inst) && <DropdownMenuItem onSelect={() => void navigate({ to: '/deployments/sandboxes/$sandboxId', params: { sandboxId }, search: { panel: 'desktop' } })}>Open desktop</DropdownMenuItem>}
          {running && <DropdownMenuItem onSelect={() => void navigate({ to: '/deployments/sandboxes/$sandboxId', params: { sandboxId }, search: { panel: 'preview' } })}>Preview a port</DropdownMenuItem>}
          {stopped && !archived && <DropdownMenuItem onSelect={() => archive.mutate(sandboxId, callbacks('Archive requested'))}>Archive</DropdownMenuItem>}
          {isSandboxError(inst) && !workspaceNeedsReview(inst) && <DropdownMenuItem onSelect={() => recover.mutate(sandboxId, callbacks('Recovery started'))}>Recover</DropdownMenuItem>}
          <DropdownMenuItem className="text-danger" onSelect={() => ask({ kind: 'delete', instance: inst })}>Delete sandbox</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>}
      <SandboxQuestions question={question} onClose={close} onDeleted={() => void navigate({ to: '/deployments/sandboxes' })} />
    </div>
  )
}
