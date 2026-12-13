/**
 * A row's "..." menu: the actions for one record in an admin list (Edit,
 * Remove). First built for Alerts; shared so every list's rows read the same.
 * The menu's trigger is the quiet square the rows package draws.
 */
import type { ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { Ellipsis } from 'lucide-react'
import { Iconify } from '@everstack/ui/icons'
import { ROW_MENU_TRIGGER } from '@everstack/ui/rows'
import { cn } from '@everstack/utils/functions/cn'

const { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } = ui

export function RowMenu({
    label,
    children,
    onCloseAutoFocus,
}: {
    label: string
    children: ReactNode
    onCloseAutoFocus?: (e: Event) => void
}) {
    return (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <button type="button" aria-label={label} className={ROW_MENU_TRIGGER} onClick={(event) => event.stopPropagation()}>
                    <Ellipsis aria-hidden className="size-4" />
                </button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" sideOffset={6} className="min-w-44 p-1" onClick={(event) => event.stopPropagation()} onCloseAutoFocus={onCloseAutoFocus}>
                {children}
            </DropdownMenuContent>
        </DropdownMenu>
    )
}

export function RowMenuItem({ icon, label, onSelect, danger, disabled }: { icon: string; label: string; onSelect: () => void; danger?: boolean; disabled?: boolean }) {
    return (
        <DropdownMenuItem disabled={disabled} onSelect={onSelect} className={cn('gap-2 text-[13px]', danger && 'text-danger focus:text-danger')}>
            <Iconify.Icon icon={icon} className="size-3.5" />
            {label}
        </DropdownMenuItem>
    )
}
