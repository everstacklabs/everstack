import { SlidingMark } from '@/components/layout/shell/sliding-tabs'
import { useEffect, useRef, useState } from 'react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { useTheme } from '@everstack/ui/components'
import { useSession, useSignOut } from '@/hooks/auth'
import { Link } from '@tanstack/react-router'
import { cn } from '@everstack/utils/functions/cn'

const {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
} = ui

const themeOptions = [
  { value: 'light', label: 'Light', icon: 'lucide:sun' },
  { value: 'dark', label: 'Dark', icon: 'lucide:moon' },
  { value: 'system', label: 'System', icon: 'lucide:monitor' },
] as const

const MENU_ITEM =
  'cursor-pointer gap-2.5 rounded-md px-2 py-1.5 text-sm text-brand-main-50 focus:bg-[var(--es-hover)]'

function getInitials(name?: string, email?: string) {
  if (name) {
    return name
      .split(' ')
      .map((n) => n[0])
      .join('')
      .toUpperCase()
      .slice(0, 2)
  }
  if (email) return email[0].toUpperCase()
  return 'U'
}

/** The account menu, from the avatar at the right of the top bar. */
export function UserMenu() {
  const { data: session } = useSession()
  const signOutMutation = useSignOut()
  const { theme, setTheme } = useTheme()
  const [themeMounted, setThemeMounted] = useState(false)
  const themeRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    setThemeMounted(true)
  }, [])

  // Get the actual user data (nested as user.user in the API response)
  const user = session?.user?.user
  const isAuthenticated = session?.authenticated
  const selectedTheme =
    themeMounted && (theme === 'system' || theme === 'light' || theme === 'dark') ? theme : 'system'
  const initials = getInitials(user?.name, user?.email)

  const avatar = (size: string) =>
    user?.avatarUrl ? (
      <img src={user.avatarUrl} alt="" className={cn(size, 'shrink-0 rounded-full object-cover')} referrerPolicy="no-referrer" />
    ) : (
      <span
        className={cn(
          size,
          'grid shrink-0 place-items-center rounded-full bg-brand-main-50 text-xs font-semibold text-brand-main-950',
        )}
      >
        {initials}
      </span>
    )

  // Always render the user icon - it provides access to account settings
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label="Account menu"
          className="grid size-8 place-items-center rounded-full outline-none transition-shadow focus-visible:ring-2 focus-visible:ring-brand-secondary-500/50 data-[state=open]:ring-2 data-[state=open]:ring-brand-secondary-300"
        >
          {avatar('size-7')}
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        side="bottom"
        align="end"
        sideOffset={6}
        className="w-60 p-1.5"
      >
        {user && (
          <div className="px-2 pb-2 pt-1.5">
            {user.name && <div className="truncate text-sm font-medium text-brand-main-50">{user.name}</div>}
            {user.email && <div className="truncate text-xs text-brand-main-400">{user.email}</div>}
          </div>
        )}
        <DropdownMenuItem asChild className={MENU_ITEM}>
          <Link to="/account/profile">
            <Iconify.Icon icon="lucide:user-round" className="size-4 text-brand-main-400" />
            Account settings
          </Link>
        </DropdownMenuItem>
        <div className="px-2 pb-1.5 pt-2">
          <div className="mb-1.5 text-xs text-brand-main-400">Theme</div>
          {/* Menu radio items, so arrow keys reach them; laid out as a
              segmented control. Choosing one keeps the menu open. */}
          <DropdownMenuRadioGroup
            ref={themeRef}
            value={themeMounted ? selectedTheme : undefined}
            onValueChange={setTheme}
            aria-label="Theme"
            className="relative grid grid-cols-3 gap-0.5 rounded-lg bg-[var(--es-press)] p-0.5 shadow-[inset_0_0_0_0.5px_var(--es-edge)]"
          >
            <SlidingMark rowRef={themeRef} watch={selectedTheme} variant="pill" className="es-control rounded-md" />
            {themeOptions.map((option) => {
              const selected = selectedTheme === option.value
              return (
                <DropdownMenuRadioItem
                  key={option.value}
                  value={option.value}
                  onSelect={(e: Event) => e.preventDefault()}
                  data-tab-on={selected || undefined}
                  className={cn(
                    'relative flex h-7 cursor-pointer items-center justify-center gap-1.5 rounded-md p-0 text-xs transition-colors [&>span:first-child]:hidden',
                    selected
                      ? 'text-brand-main-50 focus:text-brand-main-50'
                      : 'text-brand-main-300 hover:text-brand-main-50 focus:bg-[var(--es-hover)] focus:text-brand-main-50',
                  )}
                >
                  <Iconify.Icon icon={option.icon} className="size-3.5" />
                  {option.label}
                </DropdownMenuRadioItem>
              )
            })}
          </DropdownMenuRadioGroup>
        </div>
        {isAuthenticated && (
          <>
            <DropdownMenuSeparator className="my-1.5 bg-[var(--es-edge)]" />
            <DropdownMenuItem
              onClick={() => signOutMutation.mutate()}
              disabled={signOutMutation.isPending}
              className={cn(MENU_ITEM, 'text-danger focus:bg-danger-surface focus:text-danger')}
            >
              <Iconify.Icon icon="lucide:log-out" className="size-4" />
              {signOutMutation.isPending ? 'Signing out...' : 'Sign out'}
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
