import { useSession, useSignOut, getRoleName } from '@/hooks/auth'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { RuleIcon, SkelRows } from '@everstack/ui/rows'
import { getInitials } from '@/lib/member-display'
import { replayMask } from '@/lib/replay-privacy'

const { Avatar, AvatarFallback, AvatarImage, Button } = ui

// Your account on this instance: who you are once, what your role lets you
// do, and the way out. Name and email come from sign-in and are not edited here.

/** What an organization role means, in one line. */
function roleMeaning(role: string): string {
  switch (role) {
    case 'Owner':
      return 'You own this organization and reach every instance in it.'
    case 'Admin':
      return 'You manage members and reach every instance in this organization.'
    case 'Viewer':
      return 'You can look around without changing anything.'
    default:
      return 'Admins decide which instances you can reach, on Members.'
  }
}

export function AccountSettingsPage() {
  const { data: session, isLoading } = useSession()
  const signOutMutation = useSignOut()

  if (isLoading) {
    return (
      <div className="min-h-0 flex-1 overflow-y-auto">
        <SkelRows count={3} label="Loading your account" lead="avatar" lines={2} meta flush className="es-rule-b" />
      </div>
    )
  }

  const user = session?.user?.user
  if (!session?.authenticated || !user) {
    return <p className="p-6 text-[13px] text-brand-main-400">You are not signed in.</p>
  }

  const org = session.user?.organizations?.[0]
  const role = org?.role ? getRoleName(org.role) : undefined

  return (
    <div className="min-h-0 flex-1 overflow-y-auto">
      <section aria-label="You" className="flex items-center gap-3 px-4 py-4 es-rule-b">
        <Avatar className="size-10 shrink-0">
          <AvatarImage src={user.avatarUrl} />
          <AvatarFallback className="es-control text-[13px] text-brand-main-200">
            {getInitials(user.name, user.email)}
          </AvatarFallback>
        </Avatar>
        <div className="min-w-0 flex-1" {...replayMask}>
          <p className="truncate text-[15px] font-medium text-brand-main-50">{user.name || user.email}</p>
          {user.name && <p className="mt-0.5 truncate text-xs text-brand-main-400">{user.email}</p>}
        </div>
      </section>

      {org && (
        <section aria-label="Access">
          <SectionHeading title="Access" />
          <div className="flex min-h-12 items-center gap-3 px-4 py-2 es-rule-b">
            <RuleIcon icon="lucide:building-2" />
            <div className="min-w-0 flex-1">
              <span className="block truncate text-sm text-brand-main-50" {...replayMask}>
                {org.name}
              </span>
              {role && <span className="block text-xs text-brand-main-400">{roleMeaning(role)}</span>}
            </div>
            {role && <span className="shrink-0 text-xs text-brand-main-200">{role}</span>}
          </div>
        </section>
      )}

      <section aria-label="Session">
        <SectionHeading title="Session" />
        <div className="flex min-h-12 items-center gap-3 px-4 py-2 es-rule-b">
          <RuleIcon icon="lucide:log-out" />
          <div className="min-w-0 flex-1">
            <span className="block text-sm text-brand-main-50">Sign out</span>
            <span className="block text-xs text-brand-main-400">Ends your session in this browser.</span>
          </div>
          <Button variant="outline" className="h-7 shrink-0" onClick={() => signOutMutation.mutate()} disabled={signOutMutation.isPending}>
            <Iconify.Icon icon="lucide:log-out" className="size-3.5" />
            {signOutMutation.isPending ? 'Signing out...' : 'Sign out'}
          </Button>
        </div>
      </section>
    </div>
  )
}

/** A list's heading inside the page. */
function SectionHeading({ title }: { title: string }) {
  return (
    <div className="px-4 pt-4 pb-2 es-rule-b">
      <h2 className="text-[13px] font-medium text-brand-main-50">{title}</h2>
    </div>
  )
}
