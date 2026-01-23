import { useState } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import {
  useTeamMembers,
  useInviteTeamMember,
  useRemoveTeamMember,
  useRevokeInvitation,
  getRoleName,
  getRoleValue,
  useSession
} from '@/hooks/auth'


export const Route = createFileRoute('/settings/team')({
  component: TeamSettingsPage,
})

function TeamSettingsPage() {
  const { data: team, isLoading } = useTeamMembers()
  const { data: session } = useSession()
  const inviteMutation = useInviteTeamMember()
  const removeMutation = useRemoveTeamMember()
  const revokeMutation = useRevokeInvitation()

  const [inviteEmail, setInviteEmail] = useState('')
  const [inviteRole, setInviteRole] = useState('member')
  const [upgradeMessage, setUpgradeMessage] = useState<string | null>(null)


  const handleRemove = async (userId: string) => {
    if (!confirm('Are you sure you want to remove this team member?')) return
    await removeMutation.mutateAsync({ userId })
  }

  const handleRevoke = async (invitationId: string) => {
    if (!confirm('Are you sure you want to revoke this invitation?')) return
    await revokeMutation.mutateAsync({ invitationId })
  }

  const currentUserId = session?.user?.user?.id

  if (isLoading) {
    return (
      <div className="p-6">
        <div className="text-zinc-400">Loading team...</div>
      </div>
    )
  }

  const seatLimit = team?.seatLimit ?? 0
  const seatsUsed = team?.seatsUsed ?? 0
  const seatPercentage = seatLimit > 0 ? (seatsUsed / seatLimit) * 100 : 0

}
