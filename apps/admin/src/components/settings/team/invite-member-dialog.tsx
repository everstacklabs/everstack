import { useState } from 'react'
import {
  useInviteTeamMember,
  getRoleValue,
} from '@/hooks/auth'
import { ui } from '@everstacklabs/ui'

const {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} = ui

interface InviteMemberDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function InviteMemberDialog({ open, onOpenChange }: InviteMemberDialogProps) {
  const inviteMutation = useInviteTeamMember()
  const [inviteEmail, setInviteEmail] = useState('')
  const [inviteRole, setInviteRole] = useState('member')
  const [upgradeMessage, setUpgradeMessage] = useState<string | null>(null)


}
