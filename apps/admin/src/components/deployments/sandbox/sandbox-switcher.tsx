import { createContext, useContext } from 'react'
import { createPortal } from 'react-dom'
import { Link, useLocation } from '@tanstack/react-router'
import { DropdownMenu, DropdownMenuContent, DropdownMenuTrigger, DropdownMenuItem, DropdownMenuSeparator } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { sandboxPages } from '@/components/layout/shell/products'
import { replayMask } from '@/lib/replay-privacy'
import { useSandboxContext } from './sandbox-context'
import { isSandboxRunning } from './lifecycle'
import { listBucket, sandboxPhase } from './sandbox-model'

export const SandboxSwitcherTarget = createContext<HTMLElement | null>(null)
export function SandboxSwitcher({ sandboxId }: { sandboxId: string }) {
  const target = useContext(SandboxSwitcherTarget)
  const { instances } = useSandboxContext()
  const pathname = useLocation({ select: (location) => location.pathname })
  // Switching sandbox keeps the tab (Logs, Deployments), not a page below it (one deployment).
  const rest = pathname.slice(`/deployments/sandboxes/${encodeURIComponent(sandboxId)}`.length).replace(/\/$/, '')
  const page = sandboxPages.find(({ segment }) => segment && (rest === `/${segment}` || rest.startsWith(`/${segment}/`)))
  const current = instances.find((item) => item.id === sandboxId)
  // Same rows as the list page: deleted sandboxes stay out, except the one open.
  const choices = instances.filter((item) => item.id === sandboxId || listBucket(sandboxPhase(item)) !== 'deleted')
  if (!target) return null
  return createPortal(
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button type="button" aria-label="Switch sandbox" className="flex h-8 min-w-0 items-center gap-2 rounded-md px-2 text-sm font-medium hover:bg-[var(--es-hover)]">
          <Iconify.Icon icon="lucide:box" className="size-4 shrink-0 text-brand-main-400" />
          <span {...replayMask} className="truncate">{current?.name || sandboxId}</span>
          <Iconify.Icon icon="lucide:chevrons-up-down" className="size-3 shrink-0 text-brand-main-400" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-64">
        <div className="max-h-72 overflow-auto" {...replayMask}>
          {choices.map((item) => (
            <DropdownMenuItem asChild key={item.id}>
              <Link to={`/deployments/sandboxes/${encodeURIComponent(item.id)}${page ? '/' + page.segment : ''}` as never}>
                <span className={`size-1.5 shrink-0 rounded-full ${isSandboxRunning(item) ? 'bg-success-solid' : 'bg-brand-main-400'}`} />
                <span className="min-w-0 flex-1 truncate">{item.name || item.id}</span>
                {item.id === sandboxId && <Iconify.Icon icon="lucide:check" className="size-4" />}
              </Link>
            </DropdownMenuItem>
          ))}
        </div>
        <DropdownMenuSeparator />
        <DropdownMenuItem asChild><Link to="/deployments/sandboxes">All sandboxes</Link></DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>, target)
}
