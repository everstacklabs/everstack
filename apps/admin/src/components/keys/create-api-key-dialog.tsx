import { useState } from 'react'
import { ui, Copy, CheckCircle2, useCopyToClipboard } from '@everstack/ui'
import { ApiKeyType } from '@everstack/proto/everstack/api_key/v1/api_key_pb'
import { useApiKeys, useCreateApiKey } from '@/hooks/vault/use-api-keys'
import { toast } from '@everstack/ui/components'
import { cn } from '@/lib/utils'

const { Dialog, DialogContent, DialogTitle, DialogDescription, Button, Input, Label, Select, SelectTrigger, SelectValue, SelectContent, SelectItem } = ui

interface CreateApiKeyDialogProps {
    open: boolean
    onOpenChange: (open: boolean) => void
}

export function CreateApiKeyDialog({ open, onOpenChange }: CreateApiKeyDialogProps) {
    const [name, setName] = useState('')
    const [userId, setUserId] = useState('')
    const [keyType, setKeyType] = useState<ApiKeyType>(ApiKeyType.USER)
    const [createdKey, setCreatedKey] = useState<string | null>(null)
    const [copyToClipboard, clipboardState] = useCopyToClipboard()
    const createApiKeyMutation = useCreateApiKey()
    const listApiKeysQuery = useApiKeys()



    const handleCopy = () => {
        if (!createdKey) {
            toast.error('No API key to copy');
            return;
        }
        copyToClipboard(createdKey);

        // Show toast based on clipboard state (will update after promise resolves)
        setTimeout(() => {
            if (clipboardState === true) {
                toast.success('API key copied to clipboard!');
            } else if (clipboardState instanceof Error) {
                toast.error('Failed to copy API key');
            }
        }, 100);
    };

    const handleClose = () => {
        // Reset form
        setName('')
        setUserId('')
        setKeyType(ApiKeyType.USER)
        setCreatedKey(null)
        onOpenChange(false)
        listApiKeysQuery.refetch()
    }

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className='w-[600px]'>
                {!createdKey ? (
                    <>
                        <DialogTitle>Create New API Key</DialogTitle>
                        <DialogDescription className='text-white/70'>
                            Create a new API key for programmatic access to your gateway.
                        </DialogDescription>

                        <form onSubmit={handleSubmit} className='space-y-4 mt-4'>
                            <div className='space-y-2'>
                                <Label htmlFor='name'>Name *</Label>
                                <Input
                                    id='name'
                                    placeholder='My API Key'
                                    value={name}
                                    onChange={(e) => setName(e.target.value)}
                                    required
                                    className='bg-brand-main-900 border-brand-main-600'
                                />
                                <p className='text-xs text-white/50'>A descriptive name for this API key</p>
                            </div>

                            <div className='space-y-2'>
                                <Label htmlFor='userId'>User ID (Optional)</Label>
                                <Input
                                    id='userId'
                                    placeholder='user_123'
                                    value={userId}
                                    onChange={(e) => setUserId(e.target.value)}
                                    className='bg-brand-main-900 border-brand-main-600'
                                />
                                <p className='text-xs text-white/50'>Associate this key with a specific user</p>
                            </div>

                            <div className='space-y-2'>
                                <Label htmlFor='type'>Type</Label>
                                <Select
                                    value={keyType != null ? keyType.toString() : ApiKeyType.USER.toString()}
                                    onValueChange={(value) => setKeyType(parseInt(value) as ApiKeyType)}
                                >
                                    <SelectTrigger className={cn(`bg-brand-main-800 border-brand-main-600 text-white`)}>
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent className={cn(`bg-brand-main-800 border-brand-main-600 text-white`)}>
                                        <SelectItem value={ApiKeyType.USER.toString()}>
                                            User Account
                                        </SelectItem>
                                        <SelectItem value={ApiKeyType.ORG.toString()}>
                                            Service Account
                                        </SelectItem>
                                    </SelectContent>
                                </Select>
                                <p className='text-xs text-white/50'>
                                    User keys are for individual users, service keys are for applications
                                </p>
                            </div>

                            <div className='flex justify-end gap-3 pt-4'>
                                <Button
                                    type='button'
                                    variant='outline'
                                    onClick={handleClose}
                                    disabled={createApiKeyMutation.isPending}
                                >
                                    Cancel
                                </Button>
                                <Button
                                    type='submit'
                                    disabled={createApiKeyMutation.isPending || !name.trim()}
                                >
                                    {createApiKeyMutation.isPending ? 'Creating...' : 'Create API Key'}
                                </Button>
                            </div>
                        </form>
                    </>
                ) : (
                    <>
                        <DialogTitle className='flex items-center gap-2'>
                            <CheckCircle2 className='text-green-400' size={24} />
                            API Key Created Successfully
                        </DialogTitle>
                        <DialogDescription className='text-white/70'>
                            <strong className='text-yellow-400'>Important:</strong> Save this key now. You won't be able to see it again!
                        </DialogDescription>

                        <div className='space-y-4 mt-4'>
                            <div className='bg-brand-main-900 rounded-lg p-4 border border-brand-main-600'>
                                <Label className='text-xs text-white/70 mb-2 block'>Your API Key</Label>
                                <div className='flex items-center gap-2'>
                                    <code className='flex-1 font-mono text-sm text-white bg-brand-main-950 px-3 py-2 rounded break-all'>
                                        {createdKey}
                                    </code>
                                    <Button
                                        type='button'
                                        variant='outline'
                                        size='sm'
                                        onClick={handleCopy}
                                        className='flex-shrink-0'
                                    >
                                        {clipboardState ? (
                                            clipboardState instanceof Error ? (
                                                <>
                                                    <Copy size={16} className='mr-2' />
                                                    Failed
                                                </>
                                            ) : (
                                                <>
                                                    <CheckCircle2 size={16} className='mr-2' />
                                                    Copied
                                                </>
                                            )
                                        ) : (
                                            <>
                                                <Copy size={16} className='mr-2' />
                                                Copy
                                            </>
                                        )}
                                    </Button>
                                </div>
                            </div>

                            <div className='bg-yellow-500/10 border border-yellow-500/30 rounded-lg p-4'>
                                <p className='text-sm text-yellow-300'>
                                    ⚠️ Make sure to copy and save this key somewhere safe. For security reasons, you won't be able to view it again.
                                </p>
                            </div>

                            <div className='flex justify-end pt-4'>
                                <Button onClick={handleClose}>
                                    Done
                                </Button>
                            </div>
                        </div>
                    </>
                )}
            </DialogContent>
        </Dialog>
    )
}

