import { createFileRoute } from '@tanstack/react-router'
import { useState } from 'react'
import { useApiKeys } from '@/hooks/vault/use-api-keys'
import { ApiKeysTable, CreateApiKeyDialog } from '@/components/keys'
import { Iconify } from '@everstack/ui/icons'
import { Button, Loader } from '@everstack/ui/components'

export const Route = createFileRoute('/vault/api-keys/')({
    component: Vault,
})

function Vault() {
    const { data: apiKeys = [], isLoading, error } = useApiKeys()
    const [createApiKeyDialogOpen, setCreateApiKeyDialogOpen] = useState(false)

    return (
        <div className='flex flex-col h-full w-full'>
            {/* Table */}
            <div className='min-h-0 rounded-md h-full justify-center items-center overflow-hidden flex flex-col'>
                {isLoading ? (
                    <div className='flex-1 flex items-center justify-center text-white/70'>
                        <Loader loaderText='Loading API keys...' />
                    </div>
                ) : error ? (
                    <div className='flex-1 flex items-center justify-center text-red-400'>
                        Error loading API keys: {error.message}
                    </div>
                ) : apiKeys.length === 0 ? (
                    <div className='flex-1 flex flex-col h-full items-center justify-center text-white/70 gap-4'>
                        <div className='text-center flex flex-col justify-center items-center space-y-2'>
                            <span className='bg-brand-secondary-200 rounded-md p-2 inline-block mb-4'>
                                <Iconify.Icon icon="heroicons:key" className='size-10 text-brand-secondary-700' />
                            </span>
                            <h3 className='text-lg font-medium text-white'>No API keys yet</h3>
                            <p className='text-sm w-2/3 mb-4 text-center text-white/60'>
                                Use the "Create API Key" button in the top navigation or below to get started
                            </p>
                            <Button variant='default' onClick={() => setCreateApiKeyDialogOpen(true)}>
                                <div className='flex items-center gap-2'>
                                    <Iconify.Icon icon="heroicons:plus" className='size-4' />
                                    Create API Key
                                </div>
                            </Button>
                        </div>
                    </div>
                ) : (
                    <ApiKeysTable apiKeys={apiKeys} />
                )}
            </div>

            <CreateApiKeyDialog
                open={createApiKeyDialogOpen}
                onOpenChange={setCreateApiKeyDialogOpen}
            />
        </div>
    )
}
