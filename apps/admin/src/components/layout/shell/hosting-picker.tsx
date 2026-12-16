import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import type { ReactNode } from 'react'
import { replayMask } from '@/lib/replay-privacy'
import { hostingTarget } from './hosting-targets'
import type { Picker } from './hosting-navigation'
import { useHostingInfo, type HostingChoice } from './hosting-scope'

const { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel } = ui

export function HostingPicker({ picker, choices, children, className, active }: {
  picker: Picker
  choices: HostingChoice[]
  children: ReactNode
  className: string
  active?: boolean
}) {
  const project = useHostingInfo()?.project
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button type="button" className={className} aria-current={active ? 'page' : undefined}
          data-tab-on={active ? '' : undefined}>{children}</button>
      </DropdownMenuTrigger>
      <DropdownMenuContent side="bottom" align="start" sideOffset={4} className="min-w-52 max-w-72 p-1">
        <DropdownMenuLabel className="text-xs font-normal text-brand-main-400">
          {picker === 'stores' ? 'Choose a database' : picker === 'jobs' || picker === 'machines' ? 'Choose a sandbox' : 'Choose an app'}
        </DropdownMenuLabel>
        {choices.map(({ id, name, domain }) => (
          <DropdownMenuItem asChild key={id}>
            <Link {...hostingTarget(picker, { id, name }, project)} state={project && picker !== 'jobs' && picker !== 'machines' ? { hostingProject: project } : undefined}
              className="grid gap-0.5" {...replayMask}>
              <span className="truncate">{name}</span>
              {domain && <span className="truncate text-xs text-brand-main-400">{domain}</span>}
            </Link>
          </DropdownMenuItem>
        ))}
        {picker === 'stores' && !project && (
          <DropdownMenuItem asChild>
            <Link to="/deployments/sandboxes" search={{ view: 'databases' }}>Manage databases</Link>
          </DropdownMenuItem>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
