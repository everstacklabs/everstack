import { RelativeTime } from '@everstack/admin-core'
import { ListError } from '@/components/layout/shell/list-error'
import { useState } from 'react'
import { Button, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { ROW_DIVIDER, RuleIcon, SkelRows } from '@everstack/ui/rows'
import { cn } from '@everstack/utils/functions/cn'
import { useSSHKeys, useDeleteSSHKey } from '@/hooks/settings/use-ssh-keys'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
import { replayMask } from '@/lib/replay-privacy'

const {
    AlertDialog,
    AlertDialogAction,
    AlertDialogCancel,
    AlertDialogContent,
    AlertDialogDescription,
    AlertDialogFooter,
    AlertDialogHeader,
    AlertDialogTitle,
} = ui

/** The signed-in user's SSH keys for sandbox access, one row each. */
export function SSHKeysSection({ onAdd }: { onAdd?: () => void }) {
    const { data, isLoading, error, refetch } = useSSHKeys()
    const deleteMutation = useDeleteSSHKey()
    const [confirmDelete, setConfirmDelete] = useState<{ id: number; name: string } | null>(null)

    const keys = data?.keys ?? []

    const handleDelete = (keyId: number) => {
        deleteMutation.mutate(keyId, {
            onSuccess: () => {
                toast.success('SSH key deleted')
                setConfirmDelete(null)
            },
            onError: (e) => toast.error(`Failed to delete key: ${e.message}`),
        })
    }

    if (isLoading) {
        return <SkelRows count={3} label="Loading SSH keys" lead="tile" lines={2} trail="icon" flush className="es-rule-b" />
    }

    if (error) {
        return (
            <ListError title="Couldn't load SSH keys" error={error} onRetry={refetch} />
        )
    }

    if (keys.length === 0) {
        return (
            <ListEmpty
                icon="heroicons:key"
                title="No SSH keys yet"
                action={onAdd ? <Button onClick={onAdd}>Add SSH key</Button> : undefined}
            >
                Add a public key to reach your running sandboxes over SSH. Keys are scoped to your user within this
                organization.
            </ListEmpty>
        )
    }

    return (
        <>
            <ul className={cn(ROW_DIVIDER, 'es-rule-b')} aria-label="SSH keys">
                {keys.map((key) => (
                    <li key={key.id} className="flex min-h-12 items-center gap-3 px-4 py-1.5">
                        <RuleIcon icon="heroicons:key" />
                        <div className="flex min-w-0 flex-1 flex-col">
                            <span className="flex min-w-0 items-center gap-2">
                                <span className="truncate text-sm text-brand-main-50" {...replayMask}>
                                    {key.name}
                                </span>
                                {key.keyType && <span className="shrink-0 text-xs text-brand-main-400">{key.keyType}</span>}
                            </span>
                            <span className="flex min-w-0 flex-wrap gap-x-3 text-xs text-brand-main-400">
                                <span className="min-w-0 truncate font-mono" {...replayMask}>
                                    {key.fingerprint}
                                </span>
                                {key.lastUsedAt && <span>Last used <RelativeTime value={key.lastUsedAt} /></span>}
                                {key.createdAt && <span>Added <RelativeTime value={key.createdAt} /></span>}
                            </span>
                        </div>
                        <RowMenu label="SSH key actions">
                            <RowMenuItem
                                icon="lucide:trash-2"
                                label="Delete"
                                danger
                                onSelect={() => setConfirmDelete({ id: key.id, name: key.name })}
                            />
                        </RowMenu>
                    </li>
                ))}
            </ul>

            <AlertDialog open={!!confirmDelete} onOpenChange={(open) => !open && setConfirmDelete(null)}>
                <AlertDialogContent>
                    <AlertDialogHeader>
                        <AlertDialogTitle>Delete SSH key</AlertDialogTitle>
                        <AlertDialogDescription>
                            Delete "<span {...replayMask}>{confirmDelete?.name}</span>"? This cannot be undone.
                        </AlertDialogDescription>
                    </AlertDialogHeader>
                    <AlertDialogFooter>
                        <AlertDialogCancel disabled={deleteMutation.isPending}>Cancel</AlertDialogCancel>
                        <AlertDialogAction
                            variant="destructive"
                            disabled={deleteMutation.isPending}
                            onClick={(e) => {
                                // Keep the dialog open until the delete settles.
                                e.preventDefault()
                                if (confirmDelete) handleDelete(confirmDelete.id)
                            }}
                        >
                            {deleteMutation.isPending ? 'Deleting...' : 'Delete'}
                        </AlertDialogAction>
                    </AlertDialogFooter>
                </AlertDialogContent>
            </AlertDialog>
        </>
    )
}
