import { useState } from 'react'
import {
  useAddWorkspaceMember,
  useAvailableWorkspaceMembers,
  getWsRoleValue,
} from '@/hooks/auth'
import { ui } from '@everstacklabs/ui'
import { Icon } from '@iconify/react'

const {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} = ui

interface AddWorkspaceMemberDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  workspaceId: string
}

export function AddWorkspaceMemberDialog({ open, onOpenChange, workspaceId }: AddWorkspaceMemberDialogProps) {
  const addMutation = useAddWorkspaceMember(workspaceId)
  const { data: availableMembers, isLoading: loadingAvailable } = useAvailableWorkspaceMembers(
    open ? workspaceId : undefined
  )
  const [selectedUserId, setSelectedUserId] = useState('')
  const [selectedRole, setSelectedRole] = useState('member')

  const handleAdd = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!selectedUserId) return

    try {
      await addMutation.mutateAsync({
        userId: selectedUserId,
        role: getWsRoleValue(selectedRole),
      })
      onOpenChange(false)
      setSelectedUserId('')
      setSelectedRole('member')
    } catch {
      // Error handled by mutation
    }
  }

  const members = availableMembers ?? []

}
