import { useMemo, useState } from 'react'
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
import { InviteMemberDialog } from '@/components/settings/team/invite-member-dialog'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PrimaryAction } from '@/components/layout/shell/toolbar-controls'

const {
  Badge,
  Card,
  CardContent,
  Avatar,
  AvatarFallback,
  AvatarImage,
  Progress,
} = ui

export const Route = createFileRoute('/settings/team')({
  component: TeamSettingsPage,
})

function roleBadgeClass(role: string | number) {
  const name = typeof role === 'number' ? getRoleName(role).toLowerCase() : role.toLowerCase()
  switch (name) {
    case 'owner':
      return 'border-brand-secondary-500/30 bg-brand-secondary-500/10 text-brand-secondary-300'
    case 'admin':
      return 'border-info-border bg-info-surface text-info'
    case 'member':
      return 'border-success-border bg-success-surface text-success'
    default:
      return 'border-brand-main-500/40 bg-brand-main-700/40 text-brand-main-200'
  }
}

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
  const { data: team, isLoading } = useTeamMembers()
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
  const seatPercentage = seatLimit > 0 ? Math.min((seatsUsed / seatLimit) * 100, 100) : 0
  const adminCount = useMemo(
    () => members.filter((member) => ['owner', 'admin'].includes(getRoleName(member.role).toLowerCase())).length,
    [members],
  )

  const toolbar = (
    <>
      <PageToolbar>
        <span className="ml-auto" />
        {canManageMembers && <PrimaryAction label="Invite member" className="h-7" onClick={() => setInviting(true)} />}
      </PageToolbar>
      <InviteMemberDialog open={inviting} onOpenChange={setInviting} />
    </>
  )

  if (isLoading) {
  }

}
