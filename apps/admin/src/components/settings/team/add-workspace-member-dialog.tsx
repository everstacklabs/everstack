import { useEffect, useMemo, useState } from 'react'
import { useAddWorkspaceMember, useAvailableWorkspaceMembers, getWsRoleValue } from '@/hooks/auth'
import { ui } from '@everstack/ui'
import { SkelRows } from '@everstack/ui/rows'
import { cn } from '@everstack/utils/functions/cn'
import { getInitials } from '@/lib/member-display'
import { replayMask } from '@/lib/replay-privacy'
import { DialogError, DialogField, INSTANCE_ROLES, RolePicker, type RoleKey } from './member-dialog-parts'

const {
  Avatar,
  AvatarFallback,
  AvatarImage,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
} = ui

interface AddWorkspaceMemberDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  workspaceId: string
  /** Offered when nobody in the organization is left to add. */
  onInvite?: () => void
}

// A filter appears once the list is long enough to need one.
const FILTER_FROM = 7

export function AddWorkspaceMemberDialog({ open, onOpenChange, workspaceId, onInvite }: AddWorkspaceMemberDialogProps) {
  const addMutation = useAddWorkspaceMember(workspaceId)
  const available = useAvailableWorkspaceMembers(open ? workspaceId : undefined)
  const [userId, setUserId] = useState('')
  const [role, setRole] = useState<RoleKey>('member')
  const [filter, setFilter] = useState('')

  // Each opening starts clean.
  useEffect(() => {
    if (!open) return
    setUserId('')
    setRole('member')
    setFilter('')
    addMutation.reset()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  const members = available.data ?? []
  const shown = useMemo(() => {
    const q = filter.trim().toLowerCase()
    if (!q) return members
    return members.filter((m) => `${m.name ?? ''} ${m.email}`.toLowerCase().includes(q))
  }, [members, filter])
  const chosen = members.find((m) => m.userId === userId)

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!userId) return
    try {
      await addMutation.mutateAsync({ userId, role: getWsRoleValue(role) })
      onOpenChange(false)
    } catch {
      // Shown above the form.
    }
  }

  const busy = addMutation.isPending
  // Nobody left to add: the dialog only points to Invite.
  const nobody = available.isSuccess && members.length === 0

  return (
    <Dialog open={open} onOpenChange={(next) => !busy && onOpenChange(next)}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Add member</DialogTitle>
          <DialogDescription>Give someone in your organization access to this instance.</DialogDescription>
        </DialogHeader>

        <form onSubmit={submit} className="space-y-5">
          {addMutation.error && <DialogError>{(addMutation.error as Error).message}</DialogError>}

          <DialogField label="Person" htmlFor="add-member-filter">
            {available.isLoading ? (
              <SkelRows count={3} label="Loading people" lead="avatar" lines={2} flush className="es-control rounded-md" />
            ) : available.error ? (
              <DialogError>Couldn't load your organization's members. Close this and try again.</DialogError>
            ) : members.length === 0 ? (
              <div className="es-control flex items-center justify-between gap-3 rounded-md px-3 py-2.5">
                <p className="text-sm text-brand-main-300">Everyone in your organization already has access.</p>
                {onInvite && (
                  <Button type="button" variant="outline" className="h-7 shrink-0" onClick={onInvite}>
                    Invite someone new
                  </Button>
                )}
              </div>
            ) : (
              <div className="es-control overflow-hidden rounded-md">
                {members.length >= FILTER_FROM && (
                  <Input
                    id="add-member-filter"
                    type="search"
                    aria-label="Filter by name or email"
                    value={filter}
                    onChange={(e) => setFilter(e.target.value)}
                    placeholder="Filter by name or email"
                    className="h-9 rounded-none border-0 border-b border-[var(--es-edge)] bg-transparent shadow-none focus-visible:ring-0"
                  />
                )}
                <ul role="radiogroup" aria-label="Person" className="max-h-60 overflow-y-auto p-1">
                  {shown.length === 0 ? (
                    <li className="px-2 py-3 text-sm text-brand-main-400">Nobody matches "{filter.trim()}".</li>
                  ) : (
                    shown.map((m) => {
                      const active = m.userId === userId
                      return (
                        <li key={m.userId}>
                          <button
                            type="button"
                            role="radio"
                            aria-checked={active}
                            disabled={busy}
                            onClick={() => setUserId(m.userId)}
                            className={cn(
                              'flex w-full items-center gap-3 rounded px-2 py-1.5 text-left outline-none hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
                              active && 'bg-[var(--es-press)] shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]',
                            )}
                          >
                            <Avatar className="size-7 shrink-0">
                              <AvatarImage src={m.avatarUrl} />
                              <AvatarFallback className="es-control text-[11px] text-brand-main-200">
                                {getInitials(m.name, m.email)}
                              </AvatarFallback>
                            </Avatar>
                            <span className="min-w-0 flex-1" {...replayMask}>
                              <span className="block truncate text-sm text-brand-main-50">{m.name || m.email}</span>
                              {m.name && <span className="block truncate text-xs text-brand-main-400">{m.email}</span>}
                            </span>
                            <span
                              aria-hidden
                              className={cn(
                                'grid size-4 shrink-0 place-items-center rounded-full border',
                                active ? 'border-brand-main-50' : 'border-brand-main-500',
                              )}
                            >
                              {active && <span className="size-2 rounded-full bg-brand-main-50" />}
                            </span>
                          </button>
                        </li>
                      )
                    })
                  )}
                </ul>
              </div>
            )}
          </DialogField>

          {!nobody && (
            <DialogField label="Role on this instance">
              <RolePicker options={INSTANCE_ROLES} value={role} onChange={setRole} disabled={busy} />
            </DialogField>
          )}

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)} disabled={busy}>
              {nobody ? 'Close' : 'Cancel'}
            </Button>
            {!nobody && (
              <Button type="submit" disabled={busy || !chosen}>
                {busy ? 'Adding...' : chosen ? 'Add to instance' : 'Choose a person'}
              </Button>
            )}
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
