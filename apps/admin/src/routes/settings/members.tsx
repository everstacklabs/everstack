import { RelativeTime } from '@everstack/admin-core'
import { ListError } from '@/components/layout/shell/list-error'
import { useMemo, useState } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import {
  useCurrentWorkspace,
  useWorkspaceMembers,
  useRemoveWorkspaceMember,
  getWsRoleName,
  getRoleName,
  useSession,
  usePermissions,
  type WorkspaceMemberInfo,
} from '@/hooks/auth'
import { AddWorkspaceMemberDialog } from '@/components/settings/team/add-workspace-member-dialog'
import { InviteMemberDialog } from '@/components/settings/team/invite-member-dialog'
import { ui } from '@everstack/ui'
import { ROW_DIVIDER, SkelRows } from '@everstack/ui/rows'
import { cn } from '@everstack/utils/functions/cn'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
import { PrimaryAction } from '@/components/layout/shell/toolbar-controls'
import { getInitials } from '@/lib/member-display'
import { replayMask } from '@/lib/replay-privacy'

const { Avatar, AvatarFallback, AvatarImage, Button } = ui

export const Route = createFileRoute('/settings/members')({
  component: MembersSettingsPage,
})

function displayRole(member: WorkspaceMemberInfo): string {
  if (member.accessSource === 'implicit') {
    return getRoleName(member.orgRole)
  }
  return getWsRoleName(member.role)
}

function MembersSettingsPage() {
  const { data: workspace, isLoading: loadingWorkspace } = useCurrentWorkspace()
  const workspaceId = workspace?.id
  const { data: members, isLoading: loadingMembers, error, refetch } = useWorkspaceMembers(workspaceId)
  const { data: session } = useSession()
  const removeMutation = useRemoveWorkspaceMember(workspaceId)
  const { can } = usePermissions()
  const canManage = can('workspace:manage')
  // Inviting to the organization is its own permission, as it was in the topbar.
  const canInvite = can('org:manage_members')
  const [showAddDialog, setShowAddDialog] = useState(false)
  const [inviting, setInviting] = useState(false)

  const currentUserId = session?.user?.user?.id
  const isLoading = loadingWorkspace || loadingMembers

  const allMembers = members ?? []
  const implicitMembers = useMemo(
    () => allMembers.filter((m) => m.accessSource === 'implicit'),
    [allMembers],
  )
  const explicitMembers = useMemo(
    () => allMembers.filter((m) => m.accessSource === 'explicit'),
    [allMembers],
  )

  const handleRemove = async (userId: string) => {
    if (!confirm('Are you sure you want to remove this member from the instance?')) return
    await removeMutation.mutateAsync({ userId })
  }

  const addMember = workspaceId && canManage ? () => setShowAddDialog(true) : undefined

  return (
    <div className="flex h-full w-full flex-col">
      <PageTabsTrailing>
        <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
          {addMember && (
            <Button variant="outline" className="h-7" onClick={addMember}>
              Add member
            </Button>
          )}
          {canInvite && <PrimaryAction compact label="Invite member" className="h-7" onClick={() => setInviting(true)} />}
        </div>
      </PageTabsTrailing>

      <div className="min-h-0 flex-1 overflow-y-auto">
        {isLoading ? (
          <SkelRows count={4} label="Loading members" lead="avatar" lines={2} meta trail="icon" flush className="es-rule-b" />
        ) : error ? (
          <ListError title="Couldn't load members" error={error} onRetry={refetch} />
        ) : (
          <>
            {explicitMembers.length === 0 && (
              <section aria-label="Instance members">
                <SectionHeading title="Instance members" count={0} />
                <ListEmpty
                  icon="lucide:users"
                  title="No instance members yet"
                  action={addMember ? <Button onClick={addMember}>Add member</Button> : undefined}
                >
                  Add organization members to give them access to this instance.
                </ListEmpty>
              </section>
            )}
            {/* Organization admins and owners reach every instance. */}
            {implicitMembers.length > 0 && (
              <section aria-label="Organization admins">
                <SectionHeading title="Organization admins" count={implicitMembers.length} note="Managed at org level" />
                <ul className={cn(ROW_DIVIDER, 'es-rule-b')}>
                  {implicitMembers.map((member) => (
                    <MemberRow
                      key={member.userId}
                      member={member}
                      currentUserId={currentUserId}
                      onRemove={handleRemove}
                      removePending={removeMutation.isPending}
                      canManage={canManage}
                    />
                  ))}
                </ul>
              </section>
            )}

            {/* Members added to this instance itself. */}
            {explicitMembers.length > 0 && (
              <section aria-label="Instance members">
                <SectionHeading title="Instance members" count={explicitMembers.length} />
                <ul className={cn(ROW_DIVIDER, 'es-rule-b')}>
                  {explicitMembers.map((member) => (
                    <MemberRow
                      key={member.userId}
                      member={member}
                      currentUserId={currentUserId}
                      onRemove={handleRemove}
                      removePending={removeMutation.isPending}
                      canManage={canManage}
                    />
                  ))}
                </ul>
              </section>
            )}
          </>
        )}
      </div>

      {workspaceId && (
        <AddWorkspaceMemberDialog
          open={showAddDialog}
          onOpenChange={setShowAddDialog}
          workspaceId={workspaceId}
        />
      )}
      <InviteMemberDialog open={inviting} onOpenChange={setInviting} />
    </div>
  )
}

/** A list's heading inside the page: its name, count and a quiet note. */
function SectionHeading({ title, count, note }: { title: string; count: number; note?: string }) {
  return (
    <div className="flex items-baseline justify-between gap-3 px-4 pt-4 pb-2 es-rule-b">
      <h2 className="text-[13px] font-medium text-brand-main-50">
        {title}
        <span className="ml-2 tabular-nums text-brand-main-400">{count}</span>
      </h2>
      {note && <span className="text-xs text-brand-main-400">{note}</span>}
    </div>
  )
}

function MemberRow({
  member,
  currentUserId,
  onRemove,
  removePending,
  canManage,
}: {
  member: WorkspaceMemberInfo
  currentUserId: string | undefined
  onRemove: (userId: string) => void
  removePending: boolean
  canManage: boolean
}) {
  const isImplicit = member.accessSource === 'implicit'
  const isSelf = member.userId === currentUserId
  const canRemove = canManage && !isImplicit && !isSelf
  const role = displayRole(member)

  return (
    <li className="flex min-h-12 items-center gap-3 px-4 py-1.5">
      <Avatar className="size-8 shrink-0">
        <AvatarImage src={member.avatarUrl} />
        <AvatarFallback className="es-control text-xs text-brand-main-200">
          {getInitials(member.name, member.email)}
        </AvatarFallback>
      </Avatar>

      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 items-center gap-2">
          <span className="truncate text-sm text-brand-main-50" {...replayMask}>
            {member.name || member.email}
          </span>
          {isSelf && <span className="shrink-0 text-xs text-brand-main-400">You</span>}
        </div>
        <span className="block truncate text-xs text-brand-main-400" {...replayMask}>
          {member.email}
        </span>
      </div>

      <span className="shrink-0 text-xs capitalize text-brand-main-200">{role}</span>
      {isImplicit && <span className="shrink-0 text-xs text-brand-main-400">Via org</span>}

      <span className="hidden w-24 shrink-0 text-right text-xs tabular-nums text-brand-main-400 sm:block">
        <RelativeTime value={member.createdAt} />
      </span>

      {canRemove ? (
        <RowMenu label="Member actions">
          <RowMenuItem
            icon="lucide:user-minus"
            label={removePending ? 'Removing...' : 'Remove from instance'}
            danger
            onSelect={() => {
              if (!removePending) onRemove(member.userId)
            }}
          />
        </RowMenu>
      ) : (
        <span aria-hidden className="size-8 shrink-0" />
      )}
    </li>
  )
}
