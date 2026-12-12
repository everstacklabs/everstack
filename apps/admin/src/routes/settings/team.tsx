import { RelativeTime } from '@everstack/admin-core'
import { ListError } from '@/components/layout/shell/list-error'
import { useState } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import {
  useTeamMembers,
  useRemoveTeamMember,
  useRevokeInvitation,
  getRoleName,
  useSession,
  usePermissions,
} from '@/hooks/auth'
import { ui } from '@everstack/ui'
import { ROW_DIVIDER, RuleIcon, SkelRows } from '@everstack/ui/rows'
import { Button } from '@everstack/ui/components'
import { cn } from '@everstack/utils/functions/cn'
import { InviteMemberDialog } from '@/components/settings/team/invite-member-dialog'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
import { PrimaryAction } from '@/components/layout/shell/toolbar-controls'
import { getInitials } from '@/lib/member-display'
import { replayMask } from '@/lib/replay-privacy'


export const Route = createFileRoute('/settings/team')({
  component: TeamSettingsPage,
})

export function TeamSettingsPage() {
  const gate = useFeatureGate(FeatureKey.TEAM_MANAGEMENT)

  if (gate.isBlocked) {
    return (
      <FeatureGateBanner
        featureName="Team Management"
        description="Invite and manage team members with role-based access control."
        requiredTier="Basic"
        upgradeUrl={gate.upgradeUrl}
        isCE={gate.isCE}
      />
    )
  }

  return <TeamSettingsPageContent />
}

function TeamSettingsPageContent() {
  const { data: team, isLoading, error, refetch } = useTeamMembers()
  const { data: session } = useSession()
  const { can } = usePermissions()
  const canManageMembers = can('org:manage_members')
  const removeMutation = useRemoveTeamMember()
  const revokeMutation = useRevokeInvitation()
  const [inviting, setInviting] = useState(false)

  const handleRemove = async (userId: string) => {
    if (!confirm('Are you sure you want to remove this team member?')) return
    await removeMutation.mutateAsync({ userId })
  }

  const handleRevoke = async (invitationId: string) => {
    if (!confirm('Are you sure you want to revoke this invitation?')) return
    await revokeMutation.mutateAsync({ invitationId })
  }

  const currentUserId = session?.user?.user?.id
  const members = team?.members ?? []
  const pendingInvitations = team?.pendingInvitations ?? []

  const seatLimit = team?.seatLimit ?? 0
  const seatsUsed = team?.seatsUsed ?? 0
  // A full plan blocks new invites, so that one state is coloured.
  const seatsFull = seatLimit > 0 && seatsUsed >= seatLimit

  return (
    <div className="flex h-full w-full flex-col">
      <PageTabsTrailing>
        <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
          {team && (
            <span className={cn('shrink-0 text-xs tabular-nums', seatsFull ? 'text-warning' : 'text-brand-main-400')}>
              {seatLimit > 0 ? `${seatsUsed} of ${seatLimit} seats used` : 'Unlimited seats'}
            </span>
          )}
          {canManageMembers && <PrimaryAction compact label="Invite member" className="h-7" onClick={() => setInviting(true)} />}
        </div>
      </PageTabsTrailing>

      <div className="min-h-0 flex-1 overflow-y-auto">
        {isLoading ? (
          <SkelRows count={4} label="Loading team" lead="avatar" lines={2} meta trail="icon" flush className="es-rule-b" />
        ) : error ? (
          <ListError title="Couldn't load the team" error={error} onRetry={refetch} />
        ) : (
          <>
            <section aria-label="Members">
              <SectionHeading title="Members" count={members.length} />
              {members.length === 0 ? (
                <ListEmpty
                  icon="lucide:users"
                  title="No team members found"
                  action={canManageMembers ? <Button onClick={() => setInviting(true)}>Invite member</Button> : undefined}
                />
              ) : (
                <ul className={cn(ROW_DIVIDER, 'es-rule-b')}>
                  {members.map((member) => {
                    const isOwner = getRoleName(member.role).toLowerCase() === 'owner'
                    const isSelf = member.user.id === currentUserId
                    const canRemove = canManageMembers && !isSelf && !isOwner
                  })}
                </ul>
              )}
            </section>

            {pendingInvitations.length > 0 && (
              <section aria-label="Pending invitations">
                <SectionHeading title="Pending invitations" count={pendingInvitations.length} />
                <ul className={cn(ROW_DIVIDER, 'es-rule-b')}>
                  {pendingInvitations.map((invitation) => (
                    <li key={invitation.id} className="flex min-h-12 items-center gap-3 px-4 py-1.5">
                      <RuleIcon icon="lucide:mail" className="rounded-full" />

                      <div className="min-w-0 flex-1">
                        <span className="block truncate text-sm text-brand-main-200" {...replayMask}>
                          {invitation.email}
                        </span>
                        <span className="flex min-w-0 flex-wrap gap-x-3 text-xs text-brand-main-400">
                          <span className="min-w-0 truncate" {...replayMask}>
                            Invited by {invitation.invitedByEmail || 'Unknown'}
                          </span>
                          <span>Expires <RelativeTime value={invitation.expiresAt} /></span>
                        </span>
                      </div>

                      <span className="shrink-0 text-xs capitalize text-brand-main-200">{getRoleName(invitation.role)}</span>

                      {canManageMembers ? (
                        <RowMenu label="Invitation actions">
                          <RowMenuItem
                            icon="lucide:x"
                            label={revokeMutation.isPending ? 'Revoking...' : 'Revoke invitation'}
                            danger
                            onSelect={() => {
                              if (!revokeMutation.isPending) void handleRevoke(invitation.id)
                            }}
                          />
                        </RowMenu>
                      ) : (
                        <span aria-hidden className="size-8 shrink-0" />
                      )}
                    </li>
                  ))}
                </ul>
              </section>
            )}
          </>
        )}
      </div>

      <InviteMemberDialog open={inviting} onOpenChange={setInviting} />
    </div>
  )
}

/** A list's heading inside the page: its name and count. */
function SectionHeading({ title, count }: { title: string; count: number }) {
  return (
    <div className="px-4 pt-4 pb-2 es-rule-b">
      <h2 className="text-[13px] font-medium text-brand-main-50">
        {title}
        <span className="ml-2 tabular-nums text-brand-main-400">{count}</span>
      </h2>
    </div>
  )
}
