import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import type { ReactNode } from 'react'
import { replayMask } from '@/lib/replay-privacy'
import type { Picker } from './hosting-navigation'
import type { HostingChoice } from './hosting-scope'

const { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel } = ui

const routes = {
  deployments: '/deployments/sandboxes/$sandboxId/deployments',
  variables: '/deployments/sandboxes/$sandboxId/deployments/variables',
  jobs: '/deployments/sandboxes/$sandboxId/automations',
  domains: '/deployments/sandboxes/$sandboxId/deployments/domain',
} as const

export function HostingPicker({ picker, choices, children, className }: {
  picker: Picker
  choices: HostingChoice[]
  children: ReactNode
  className: string
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button type="button" className={className}>{children}</button>
      </DropdownMenuTrigger>
      <DropdownMenuContent side="bottom" align="start" sideOffset={4} className="min-w-52 max-w-72 p-1">
        <DropdownMenuLabel className="text-xs font-normal text-brand-main-400">
          {picker === 'jobs' ? 'Choose a sandbox' : 'Choose an app'}
        </DropdownMenuLabel>
        {choices.map(({ id, name, domain }) => (
          <DropdownMenuItem asChild key={id}>
            <Link to={routes[picker]} params={{ sandboxId: id }} className="grid gap-0.5" {...replayMask}>
              <span className="truncate">{name}</span>
              {domain && <span className="truncate text-xs text-brand-main-400">{domain}</span>}
            </Link>
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
