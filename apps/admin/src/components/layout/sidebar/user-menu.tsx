import { useEffect, useState } from 'react'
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

}
