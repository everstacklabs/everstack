import { useEffect, useState } from 'react'
import { useInviteTeamMember, getRoleValue } from '@/hooks/auth'
import { ui } from '@everstack/ui'
import { DialogError, DialogField, ORG_ROLES, RolePicker, type RoleKey } from './member-dialog-parts'

const {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  toast,
} = ui

interface InviteMemberDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function InviteMemberDialog({ open, onOpenChange }: InviteMemberDialogProps) {
  const inviteMutation = useInviteTeamMember()
  const [email, setEmail] = useState('')
  const [role, setRole] = useState<RoleKey>('member')
  const [upgradeMessage, setUpgradeMessage] = useState<string | null>(null)

  // Each opening starts clean.
  useEffect(() => {
    if (!open) return
    setEmail('')
    setRole('member')
    setUpgradeMessage(null)
    inviteMutation.reset()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setUpgradeMessage(null)
    try {
      const result = (await inviteMutation.mutateAsync({ email: email.trim(), role: getRoleValue(role) })) as {
        upgradeMessage?: string
      }
      // A full plan answers with a message instead of sending.
      if (result.upgradeMessage) {
        setUpgradeMessage(result.upgradeMessage)
        return
      }
      toast.success('Invitation sent')
      onOpenChange(false)
    } catch {
      // Shown above the form.
    }
  }

  const busy = inviteMutation.isPending

  return (
    <Dialog open={open} onOpenChange={(next) => !busy && onOpenChange(next)}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Invite member</DialogTitle>
          <DialogDescription>
            They get an email to join your organization. The invitation shows under Pending invitations until they accept.
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={submit} className="space-y-5">
          {upgradeMessage && (
            <p role="status" className="rounded-md border border-warning-border bg-warning-surface px-3 py-2 text-sm text-warning">
              {upgradeMessage}
            </p>
          )}
          {inviteMutation.error && <DialogError>{(inviteMutation.error as Error).message}</DialogError>}

          <DialogField label="Email" htmlFor="invite-email">
            <Input
              id="invite-email"
              type="email"
              autoComplete="off"
              placeholder="colleague@company.com"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              disabled={busy}
              required
            />
          </DialogField>

          <DialogField label="Role in the organization">
            <RolePicker options={ORG_ROLES} value={role} onChange={setRole} disabled={busy} />
          </DialogField>

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)} disabled={busy}>
              Cancel
            </Button>
            <Button type="submit" disabled={busy || !email.trim()}>
              {busy ? 'Sending...' : 'Send invitation'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
