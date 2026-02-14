import { useState } from 'react'
import { Loader, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { useSSHKeys, useAddSSHKey, useDeleteSSHKey } from '@/hooks/settings/use-ssh-keys'

export function SSHKeysSection() {
    const { data, isLoading } = useSSHKeys()
    const addMutation = useAddSSHKey()
    const deleteMutation = useDeleteSSHKey()
    const [showAdd, setShowAdd] = useState(false)
    const [name, setName] = useState('')
    const [publicKey, setPublicKey] = useState('')
    const [confirmDelete, setConfirmDelete] = useState<number | null>(null)

    const keys = data?.keys ?? []

    const handleAdd = () => {
        if (!name.trim() || !publicKey.trim()) {
            toast.error('Name and public key are required')
            return
        }
        addMutation.mutate(
            { name: name.trim(), publicKey: publicKey.trim() },
            {
                onSuccess: () => {
                    toast.success('SSH key added')
                    setName('')
                    setPublicKey('')
                    setShowAdd(false)
                },
                onError: (e) => toast.error(`Failed to add key: ${e.message}`),
            }
        )
    }

    const handleDelete = (keyId: number) => {
        deleteMutation.mutate(keyId, {
            onSuccess: () => {
                toast.success('SSH key deleted')
                setConfirmDelete(null)
            },
            onError: (e) => toast.error(`Failed to delete key: ${e.message}`),
        })
    }

    return (
        <div className="space-y-4">
            <div className="flex items-center justify-between">
                <div>
                    <h3 className="text-sm font-medium text-white">SSH Keys</h3>
                    <p className="text-xs text-white/50 mt-0.5">
                        Manage SSH keys for sandbox access. Keys are scoped to your user within this organization.
                    </p>
                </div>
                <button
                    onClick={() => setShowAdd(!showAdd)}
                    className="px-3 py-1.5 bg-brand-secondary-600 hover:bg-brand-secondary-500 text-white text-xs rounded transition-colors"
                >
                    Add SSH Key
                </button>
            </div>

            {/* Add Key Form */}
            {showAdd && (
                <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-4 space-y-3">
                    <div>
                        <label className="block text-xs text-white/60 mb-1">Name</label>
                        <input
                            type="text"
                            value={name}
                            onChange={(e) => setName(e.target.value)}
                            placeholder="e.g. My Laptop"
                            className="w-full px-3 py-1.5 bg-brand-main-900 border border-brand-main-600 rounded text-sm text-white placeholder:text-white/30 focus:outline-none focus:border-brand-secondary-500"
                        />
                    </div>
                    <div>
                        <label className="block text-xs text-white/60 mb-1">Public Key</label>
                        <textarea
                            value={publicKey}
                            onChange={(e) => setPublicKey(e.target.value)}
                            placeholder="ssh-ed25519 AAAA... or ssh-rsa AAAA..."
                            rows={3}
                            className="w-full px-3 py-1.5 bg-brand-main-900 border border-brand-main-600 rounded text-sm text-white font-mono placeholder:text-white/30 focus:outline-none focus:border-brand-secondary-500 resize-none"
                        />
                    </div>
                    <div className="flex justify-end gap-2">
                        <button
                            onClick={() => setShowAdd(false)}
                            className="px-3 py-1.5 text-xs text-white/60 hover:text-white transition-colors"
                        >
                            Cancel
                        </button>
                        <button
                            onClick={handleAdd}
                            disabled={addMutation.isPending}
                            className="px-3 py-1.5 bg-brand-secondary-600 hover:bg-brand-secondary-500 text-white text-xs rounded transition-colors disabled:opacity-50"
                        >
                            {addMutation.isPending ? 'Adding...' : 'Add Key'}
                        </button>
                    </div>
                </div>
            )}

            {/* Keys List */}
            {isLoading ? (
                <Loader loaderText="Loading SSH keys..." />
            ) : keys.length === 0 ? (
                <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-6 text-center">
                    <Iconify.Icon icon="heroicons:key" className="size-8 text-white/20 mx-auto mb-2" />
                    <p className="text-sm text-white/40">No SSH keys configured</p>
                    <p className="text-xs text-white/25 mt-1">Add a public key to enable SSH access to sandboxes</p>
                </div>
            ) : (
                <div className="space-y-2">
                    {keys.map((key) => (
                        <div
                            key={key.id}
                            className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-3 flex items-center justify-between"
                        >
                            <div className="flex-1 min-w-0">
                                <div className="flex items-center gap-2">
                                    <Iconify.Icon icon="heroicons:key" className="size-4 text-brand-secondary-400 shrink-0" />
                                    <span className="text-sm font-medium text-white truncate">{key.name}</span>
                                    <span className="text-[10px] px-1.5 py-0.5 bg-brand-main-700 text-white/50 rounded">{key.keyType}</span>
                                </div>
                                <div className="mt-1 flex items-center gap-3 text-xs text-white/40">
                                    <span className="font-mono truncate">{key.fingerprint}</span>
                                    {key.lastUsedAt && (
                                        <span>Last used: {new Date(key.lastUsedAt).toLocaleDateString()}</span>
                                    )}
                                    {key.createdAt && (
                                        <span>Added: {new Date(key.createdAt).toLocaleDateString()}</span>
                                    )}
                                </div>
                            </div>
                            <div className="shrink-0 ml-3">
                                {confirmDelete === key.id ? (
                                    <div className="flex items-center gap-1">
                                        <button
                                            onClick={() => handleDelete(key.id)}
                                            disabled={deleteMutation.isPending}
                                            className="px-2 py-1 text-xs text-red-400 hover:text-red-300 transition-colors disabled:opacity-50"
                                        >
                                            Confirm
                                        </button>
                                        <button
                                            onClick={() => setConfirmDelete(null)}
                                            className="px-2 py-1 text-xs text-white/40 hover:text-white/60 transition-colors"
                                        >
                                            Cancel
                                        </button>
                                    </div>
                                ) : (
                                    <button
                                        onClick={() => setConfirmDelete(key.id)}
                                        className="p-1 rounded text-red-400/60 hover:text-red-400 hover:bg-red-500/10 transition-colors"
                                        title="Delete key"
                                    >
                                        <Iconify.Icon icon="heroicons:trash" className="size-4" />
                                    </button>
                                )}
                            </div>
                        </div>
                    ))}
                </div>
            )}
        </div>
    )
}
