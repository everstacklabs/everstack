import { Link } from '@tanstack/react-router'
import { Box, ChevronRight, Plus, Rocket } from 'lucide-react'
import { ui } from '@everstack/ui'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import type { HostingActions } from './use-hosting-actions'

const { Button, DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } = ui
const newSandbox = { to: '/deployments/sandboxes/new', search: { advanced: false } } as const

export function AddMenu({ actions }: { actions: HostingActions }) {
  const { items, open, addButton, dialog } = actions
  if (!items.length) return null
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="outline" size="sm" ref={addButton} className="h-7 gap-1.5 px-2.5 text-[13px] data-[state=open]:bg-[var(--es-press)]">
          <Plus aria-hidden className="size-3.5" />Add
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" sideOffset={6} className="min-w-52" onCloseAutoFocus={(event) => { if (dialog) event.preventDefault() }}>
        {items.map(({ kind, label, icon: Icon }) => kind === 'sandbox' ? (
          <DropdownMenuItem asChild key={kind}>
            <Link {...newSandbox}><Icon aria-hidden />{label}</Link>
          </DropdownMenuItem>
        ) : (
          <DropdownMenuItem key={kind} onSelect={() => open(kind)}><Icon aria-hidden />{label}</DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

const choice = 'flex w-full items-center gap-3 px-3.5 py-3 text-left text-brand-main-50 outline-none first:rounded-t-xl last:rounded-b-xl hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]'

export function EmptyHosting({ actions }: { actions: HostingActions }) {
  const { items, open } = actions
  const choices = items.length > 0 && (
    <div className="grid w-96 max-w-full divide-y divide-[var(--es-edge)] rounded-xl bg-[var(--es-raised-bg)] shadow-[var(--es-shadow-control)]">
      {items.map(({ kind, label, icon, firstStep, description }) => {
        const Icon = firstStep ? Rocket : icon
        const content = (
          <>
            <Icon aria-hidden className="size-4 shrink-0 text-brand-main-200" />
            <span className="grid min-w-0 flex-1 gap-0.5">
              <span className="text-sm font-medium">{firstStep ?? label}</span>
              <span className="text-xs leading-4 text-brand-main-300">{description}</span>
            </span>
            <ChevronRight aria-hidden className="size-3.5 shrink-0 text-brand-main-400" />
          </>
        )
        return kind === 'sandbox'
          ? <Link {...newSandbox} key={kind} className={choice}>{content}</Link>
          : <button type="button" key={kind} className={choice} onClick={(event) => open(kind, event.currentTarget)}>{content}</button>
      })}
    </div>
  )
  return (
    <ListEmpty icon={Box} title="Nothing hosted yet" action={choices}>
      {!items.length && 'An instance admin can add the first app or site.'}
    </ListEmpty>
  )
}
