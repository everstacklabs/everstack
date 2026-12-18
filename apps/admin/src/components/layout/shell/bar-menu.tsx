import { createContext, type ComponentProps, type ReactNode, type RefObject } from 'react'
import { Iconify } from '@everstack/ui/icons'
import { cn } from '@/lib/utils'

/** A menu or dialog opened from the drawer must receive focus after it closes. */
export const NavigationAction = createContext<(action?: () => void) => void>((action) => action?.())

/** The phone drawer's opener. Focus returns here when a dialog started from
 * the drawer closes after its own trigger unmounted with the drawer. */
export const NavigationOpener = createContext<RefObject<HTMLButtonElement | null> | undefined>(undefined)

/** A trigger in the top bar: quiet until hovered or open. Same as cloud's. */
export const BAR_TRIGGER =
  'flex h-8 min-w-0 items-center gap-2 rounded-md px-1.5 text-sm font-medium text-brand-main-50 outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] data-[state=open]:bg-[var(--es-hover)]'
export const MENU_ITEM =
  'cursor-pointer gap-2.5 rounded-md px-2 py-1.5 text-sm text-brand-main-50 focus:bg-[var(--es-hover)]'

export function BarSwitcher({ children, mark, className, ...props }: ComponentProps<'button'> & { mark?: ReactNode }) {
  return (
    <button type="button" className={cn(BAR_TRIGGER, className)} {...props}>
      {mark}
      <span className="max-w-48 truncate">{children}</span>
      <Iconify.Icon icon="lucide:chevrons-up-down" className="size-3.5 shrink-0 text-brand-main-400" />
    </button>
  )
}
