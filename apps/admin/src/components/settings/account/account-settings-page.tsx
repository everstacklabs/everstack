import { useSession, useSignOut } from '@/hooks/auth'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { SkelBlock, SkelLine } from '@everstack/ui/rows'
import { replayMask } from '@/lib/replay-privacy'
import { CARD, SettingsCard, SettingsRow } from '@/components/deployments/sandbox/settings-rows'

const { Button } = ui

// Your account on this instance: who you are, then a card per area
// (profile, session). Each card opens with its state in a few words.

// Helper to format role from proto enum to display string
function formatRole(role?: number): string {
    switch (role) {
        case 1: return 'owner'
        case 2: return 'admin'
        case 3: return 'member'
        default: return 'member'
    }
}

function initialsFor(name?: string, email?: string): string {
    const trimmed = name?.trim()
    if (trimmed) {
        return trimmed
            .split(/\s+/)
            .map((part) => part[0])
            .join('')
            .toUpperCase()
            .slice(0, 2)
    }
    return (email?.charAt(0) ?? '?').toUpperCase()
}

const capitalize = (value: string) => value.charAt(0).toUpperCase() + value.slice(1)

export function AccountSettingsPage() {
    const { data: session, isLoading } = useSession()
    const signOutMutation = useSignOut()

    if (isLoading) {
        return (
            <div className="min-h-0 flex-1 overflow-auto">
                <div className="space-y-7 px-4 py-4 pb-10 [&_section>div:last-child>div]:px-0" role="status" aria-busy="true" aria-label="Loading account">
                    <div className={`${CARD} flex items-center gap-4 p-4`}>
                        <SkelBlock className="size-10 rounded-lg" />
                        <div className="flex-1 space-y-2">
                            <SkelLine className="w-40" />
                            <SkelLine className="w-64" />
                        </div>
                    </div>
                    <div className="grid gap-7 lg:grid-cols-2">
                        <SettingsCard id="profile" title="Profile">
                            <SettingsRow label="Name"><SkelLine className="w-32" /></SettingsRow>
                            <SettingsRow label="Email"><SkelLine className="w-40" /></SettingsRow>
                            <SettingsRow label="Role"><SkelLine className="w-16" /></SettingsRow>
                        </SettingsCard>
                        <SettingsCard id="session" title="Session">
                            <SettingsRow label="Sign out of your account"><SkelBlock className="h-8 w-24" /></SettingsRow>
                        </SettingsCard>
                    </div>
                </div>
            </div>
        )
    }

    if (!session?.authenticated || !session?.user?.user) {
        return <p className="p-6 text-[13px] text-brand-main-400">You are not signed in.</p>
    }

    // UserWithOrganizations structure: { user: User, organizations: Organization[] }
    const userWithOrgs = session.user
    const userData = userWithOrgs?.user
    const primaryOrg = userWithOrgs?.organizations?.[0]
    const role = formatRole(primaryOrg?.role)

    const handleSignOut = () => {
        signOutMutation.mutate()
    }

    return (
        <div className="min-h-0 flex-1 overflow-auto">
            <div className="space-y-7 px-4 py-4 pb-10 [&_section>div:last-child>div]:px-0">
                <section id="summary" aria-label="Summary" className={`${CARD} flex flex-wrap items-center gap-x-4 gap-y-2 py-4`}>
                    <span
                        aria-hidden="true"
                        className="grid size-10 shrink-0 place-items-center rounded-lg bg-[var(--es-control-bg)] text-[13px] font-medium text-brand-main-200"
                    >
                        {initialsFor(userData?.name, userData?.email)}
                    </span>
                    <div className="min-w-0 flex-1" {...replayMask}>
                        <p className="truncate text-[15px] font-medium text-brand-main-50 capitalize">{userData?.name || userData?.email}</p>
                        <p className="mt-0.5 truncate text-xs text-brand-main-400">
                            {[userData?.email, capitalize(role), primaryOrg?.name].filter(Boolean).join(' · ')}
                        </p>
                    </div>
                </section>

                <div className="grid gap-7 lg:grid-cols-2">
                    <SettingsCard
                        id="profile"
                        title="Profile"
                        info="Your personal account information on this instance."
                    >
                        <SettingsRow label="Name">
                            <span {...replayMask} className="text-[13px] text-brand-main-50 capitalize">{userData?.name || 'Not set'}</span>
                        </SettingsRow>
                        <SettingsRow label="Email">
                            <span {...replayMask} className="break-all text-[13px] text-brand-main-50">{userData?.email}</span>
                        </SettingsRow>
                        <SettingsRow label="Role" detail={role === 'owner' ? 'You own this organization.' : undefined}>
                            <span className="text-[13px] text-brand-main-50">{capitalize(role)}</span>
                        </SettingsRow>
                    </SettingsCard>

                    <SettingsCard
                        id="session"
                        title="Session"
                        headline="Signed in"
                        sub="Signing out takes you back to the sign-in page."
                    >
                        <SettingsRow label="Sign out of your account">
                            <Button
                                size="sm" className="h-7"
                                variant="outline"
                                onClick={handleSignOut}
                                disabled={signOutMutation.isPending}
                            >
                                <Iconify.Icon icon="lucide:log-out" className="size-3.5" />
                                {signOutMutation.isPending ? 'Signing out...' : 'Sign out'}
                            </Button>
                        </SettingsRow>
                    </SettingsCard>
                </div>
            </div>
        </div>
    )
}
