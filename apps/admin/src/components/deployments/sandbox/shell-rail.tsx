import { useState } from 'react'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import type { ShellSessionRow } from '@/hooks/deployments/use-sandbox'
import { useKillShellSession } from '@/hooks/deployments/use-sandbox'
import { cn } from '@/lib/utils'
import { CONSOLE_META, CONSOLE_SECONDARY, ConsoleConfirm } from './console-panel'
import { shellRows } from './shell-set'

const { Tooltip, TooltipProvider } = ui

function started(unix: number, now: number): string | undefined {
  if (!unix) return undefined
  const minutes = Math.max(0, Math.floor((now / 1000 - unix) / 60))
  if (minutes < 1) return 'started just now'
  if (minutes < 60) return `started ${minutes} min ago`
  const hours = Math.floor(minutes / 60)
  return hours < 24 ? `started ${hours} h ago` : `started ${Math.floor(hours / 24)} d ago`
}

const FOCUS = 'outline-none focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]'
const TILE = 'relative grid size-8 place-items-center rounded-lg border border-[var(--es-edge-strong)] font-mono text-[13px] tabular-nums transition-colors'
// The shell on screen takes the sidebar's selected-row finish (ROW_ON in
// layout/shell/sidebar.tsx). The rest are bare, and hover sits one step
// between the two.
const TILE_ON = 'bg-[var(--es-press)] font-medium text-brand-main-50 shadow-[var(--es-selected-shadow)]'
const TILE_OFF = 'text-brand-main-300 group-hover/tile:bg-[var(--es-hover)] group-hover/tile:text-brand-main-50 light:text-brand-main-450'
const TILE_BUTTON = cn('flex w-full flex-col items-center gap-1.5 rounded-md py-1', FOCUS)
const CAPTION = 'text-[11px] leading-none'

/**
 * The shells in this sandbox, as a slim rail of numbered tiles beside the
 * terminal. Each says where it stands: on screen in this tab, open somewhere
 * else, or idle with nobody on it (a dashed tile). A dot marks output you
 * have not seen. A shell keeps running when you switch away from it.
 */
export function ShellRail({ sandboxId, sessions, open, activeId, unread, onSelect, onCreate, onClose }: {
  sandboxId: string
  /** The shells the sandbox reports. */
  sessions: ShellSessionRow[]
  /** The shells this tab holds open. */
  open: string[]
  activeId: string
  /** Shells with output since they were last on screen. */
  unread: string[]
  onSelect: (id: string) => void
  onCreate: () => void
  /** The shell has ended, or this tab has let go of it. */
  onClose: (id: string) => void
}) {
  const kill = useKillShellSession(sandboxId)
  const [ending, setEnding] = useState<{ id: string; label: string; listed: boolean }>()
  const [now] = useState(() => Date.now())
  const rows = shellRows(sessions, open)
  return (
    <nav aria-label="Shells" className="flex w-16 shrink-0 flex-col items-center gap-2 overflow-y-auto border-r border-[var(--es-edge)] px-1.5 py-3 scrollbar-hide">
      <TooltipProvider>
        {rows.map((row, index) => {
          const active = row.id === activeId
          const mine = open.includes(row.id)
          const others = Math.max(0, row.attached_clients - (mine ? 1 : 0))
          const unattended = !mine && others === 0
          const fresh = !active && unread.includes(row.id)
          const caption = active ? 'this tab'
            : others ? `${others} other`
            : row.idle_seconds >= 60 ? `idle ${Math.floor(row.idle_seconds / 60)}m`
            : mine ? 'open' : 'idle'
          const label = `Shell ${index + 1}`
          const since = started(row.created_unix, now)
          const about = active
            ? others ? `On screen here and in ${others === 1 ? '1 other tab' : `${others} other tabs`}. Everyone sees the same shell.` : 'On screen in this tab.'
            : mine ? fresh ? 'Running in this tab, with output you have not seen.' : 'Running in this tab, in the background.'
            : others ? `Open in ${others === 1 ? '1 other tab' : `${others} other tabs`}. Open it here to share the same shell.`
            : 'Nobody is attached. It is still running whatever you left in it and will be here when you come back.'
          return (
            <div key={row.id} className="group/tile relative w-full">
              <Tooltip
                side="right"
                content={
                  <span className="block max-w-60 px-2.5 py-1.5 text-left text-xs leading-5 text-pretty">
                    <span className="flex items-baseline gap-2">
                      <span className="font-medium">{label}</span>
                      {since && <span className="opacity-70">{since}</span>}
                    </span>
                    <span className="mt-0.5 block opacity-70">{about}</span>
                  </span>
                }
              >
                <button type="button" aria-current={active ? 'true' : undefined} onClick={() => onSelect(row.id)} className={TILE_BUTTON}>
                  <span className={cn(TILE, active ? TILE_ON : TILE_OFF, unattended && 'border-dashed')}>
                    <span className="sr-only">Shell </span>{index + 1}
                    {fresh && <span className="absolute -top-1 -right-1 size-2 rounded-full bg-brand-main-50 ring-2 ring-[var(--term-bg)] group-focus-within/tile:opacity-0 group-hover/tile:opacity-0"><span className="sr-only">, new output</span></span>}
                  </span>
                  <span className={cn(CAPTION, CONSOLE_META)}>{caption}</span>
                </button>
              </Tooltip>
              <button
                type="button"
                aria-label="End shell"
                onClick={() => setEnding({ id: row.id, label, listed: sessions.some((session) => session.id === row.id) })}
                className={cn('es-raised absolute -top-1 right-0.5 grid size-4 place-items-center rounded-full opacity-0 transition-opacity hover:text-brand-main-50 focus-visible:opacity-100 group-hover/tile:opacity-100', FOCUS, CONSOLE_SECONDARY)}
              >
                <Iconify.Icon icon="lucide:x" className="size-2.5" />
              </button>
            </div>
          )
        })}
      </TooltipProvider>
      <button type="button" onClick={onCreate} aria-label="New shell" className={cn('group/tile mt-1 transition-colors hover:text-brand-main-50', TILE_BUTTON, CONSOLE_META)}>
        <span className="grid size-8 place-items-center rounded-lg transition-colors group-hover/tile:bg-[var(--es-hover)]">
          <Iconify.Icon icon="lucide:plus" className="size-4" />
        </span>
        <span className={CAPTION}>new</span>
      </button>
      <ConsoleConfirm
        open={!!ending}
        title={ending ? `End ${ending.label}?` : ''}
        description="Commands still running in it will stop. Other shells keep running."
        confirmLabel="End shell"
        pending={kill.isPending}
        onConfirm={() => {
          if (!ending) return
          // A shell the sandbox does not report lives only in this tab: letting go of it ends it.
          if (!ending.listed) {
            onClose(ending.id)
            setEnding(undefined)
            return
          }
          kill.mutate(ending.id, {
            onSuccess: () => onClose(ending.id),
            onError: (error) => toast.error(error.message),
            onSettled: () => setEnding(undefined),
          })
        }}
        onCancel={() => setEnding(undefined)}
      />
    </nav>
  )
}
