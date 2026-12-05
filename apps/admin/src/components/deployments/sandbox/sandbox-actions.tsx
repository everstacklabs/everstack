import { useNavigate } from '@tanstack/react-router'
import { Button, DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { useArchiveSandbox, useRecoverSandbox, useReviveSandbox, useStopSandbox, useTerminateSandbox } from '@/hooks/deployments/use-sandbox'
import { cn } from '@/lib/utils'
import { useSandboxContext } from './sandbox-context'
import { isSandboxError, isSandboxIntermediate, isSandboxRunning, isSandboxStopped, sandboxStatusLabel } from './lifecycle'

export function SandboxActions({ sandboxId }: { sandboxId: string }) {
  const navigate = useNavigate()
  const { instances } = useSandboxContext()
  const inst = instances.find((item) => item.id === sandboxId)
  const start = useReviveSandbox()
  const stop = useStopSandbox()
  const recover = useRecoverSandbox()
  const archive = useArchiveSandbox()
  const terminate = useTerminateSandbox()
  if (!inst) return null

  const running = isSandboxRunning(inst)
  const stopped = isSandboxStopped(inst)
  const archived = inst.lifecycleState === 'archived'
  const destroyed = ['terminated', 'deleted'].includes(inst.lifecycleState ?? '')
  const busy = isSandboxIntermediate(inst) || [start, stop, archive, recover, terminate].some((action) => action.isPending)
  const callbacks = (message: string) => ({
    onSuccess: () => toast.success(message),
    onError: (err: Error) => toast.error(err.message),
  })
  const status = sandboxStatusLabel(inst)
  const failed = isSandboxError(inst)
  return (
    <div className="flex items-center gap-1">
      {/* The state reads as a pill; only a running or failed sandbox takes a colour. */}
      <span className={cn(
        'mr-1 inline-flex h-6 items-center gap-1.5 rounded-full px-2 text-xs font-medium capitalize max-lg:px-1.5',
        running ? 'bg-success-surface text-success' : failed ? 'bg-danger-surface text-danger' : 'bg-[var(--es-hover)] text-brand-main-200 light:text-brand-main-400',
      )}>
        <span className={cn('size-1.5 rounded-full', running ? 'bg-success-solid' : failed ? 'bg-danger-solid' : 'bg-brand-main-400')} />
        <span className="max-lg:sr-only">{status}</span>
      </span>
      {(running || stopped || archived) && (
        <Button size="sm" variant="outline" disabled={busy} aria-label={running ? 'Stop sandbox' : 'Start sandbox'}
          onClick={() => running ? stop.mutate(sandboxId, callbacks('Stop requested')) : start.mutate(sandboxId, callbacks('Start requested'))}>
          <Iconify.Icon className="size-3.5" icon={running ? 'lucide:square' : 'lucide:play'} />
          <span className="max-sm:hidden">{running ? 'Stop' : 'Start'}</span>
        </Button>
      )}
      {!destroyed && <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon" disabled={busy} className="size-8" aria-label="More sandbox actions"><Iconify.Icon icon="lucide:ellipsis" className="size-4" /></Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {running && <DropdownMenuItem onSelect={() => void navigate({ to: '/deployments/sandboxes/$sandboxId', params: { sandboxId }, search: { panel: 'preview' } })}>Preview a port</DropdownMenuItem>}
          {stopped && !archived && <DropdownMenuItem onSelect={() => archive.mutate(sandboxId, callbacks('Archive requested'))}>Archive</DropdownMenuItem>}
          {isSandboxError(inst) && <DropdownMenuItem onSelect={() => recover.mutate(sandboxId, callbacks('Recovery started'))}>Recover</DropdownMenuItem>}
          <DropdownMenuItem className="text-danger" onSelect={() => {
            if (window.confirm('Destroy this sandbox? The workspace and its data will be removed.')) {
              terminate.mutate(sandboxId, { ...callbacks('Delete requested'), onSuccess: () => {
                toast.success('Delete requested')
                void navigate({ to: '/deployments/sandboxes', search: { tab: 'instances' } })
              } })
            }
          }}>Delete sandbox</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>}
    </div>
  )
}
