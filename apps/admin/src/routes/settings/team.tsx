import { useMemo } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import {
  useTeamMembers,
  useRemoveTeamMember,
  useRevokeInvitation,
  getRoleName,
  useSession
} from '@/hooks/auth'

const {
  Button,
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
      return 'border-blue-500/30 bg-blue-500/10 text-blue-300'
    case 'member':
      return 'border-emerald-500/30 bg-emerald-500/10 text-emerald-300'
    default:
      return 'border-brand-main-500/40 bg-brand-main-700/40 text-brand-main-200'
  }
}

export function TeamSettingsPage() {
  const { data: team, isLoading } = useTeamMembers()
  const { data: session } = useSession()
  const removeMutation = useRemoveTeamMember()
  const revokeMutation = useRevokeInvitation()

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
  const remainingSeats = seatLimit > 0 ? Math.max(seatLimit - seatsUsed, 0) : 0
  const canInvite = seatLimit === 0 || seatsUsed < seatLimit

  const adminCount = useMemo(
    () => members.filter((member) => ['owner', 'admin'].includes(getRoleName(member.role).toLowerCase())).length,
    [members],
  )

  if (isLoading) {
  }

}
