import { createFileRoute } from '@tanstack/react-router'
import { useState } from 'react'
import { useFunctions } from '@/hooks/deployments/use-functions'
import { FunctionsTable, CreateFunctionDialog, EditFunctionDialog } from '@/components/deployments/functions'
import { Iconify } from '@everstack/ui/icons'
import { Button, Loader } from '@everstack/ui/components'
import type { Function } from '@/server/functions'

export const Route = createFileRoute('/deployments/functions')({
    component: FunctionsPage,
})

function FunctionsPage() {
    const { data: functions = [], isLoading, error } = useFunctions()
    const [createDialogOpen, setCreateDialogOpen] = useState(false)
    const [editDialogOpen, setEditDialogOpen] = useState(false)
    const [editingFunction, setEditingFunction] = useState<Function | null>(null)

    const handleEdit = (fn: Function) => {
        setEditingFunction(fn)
        setEditDialogOpen(true)
    }

    const handleEditDialogClose = (open: boolean) => {
        setEditDialogOpen(open)
        if (!open) {
            setEditingFunction(null)
        }
    }

    return (
        <div className='flex flex-col h-full w-full'>
            <div className='min-h-0 h-full justify-center items-center overflow-hidden flex flex-col'>
                {isLoading ? (
                    <div className='flex-1 flex items-center justify-center text-white/70'>
                        <Loader loaderText='Loading functions...' />
                    </div>
                ) : error ? (
                    <div className='flex-1 flex items-center justify-center text-red-400'>
                        Error loading functions: {error.message}
                    </div>
                ) : functions.length === 0 ? (
                    <div className='flex-1 flex flex-col h-full items-center justify-center text-white/70 gap-4'>
                        <div className='text-center flex flex-col justify-center items-center space-y-2'>
                            <span className='bg-brand-secondary-200 rounded-md p-2 inline-block mb-4'>
                                <Iconify.Icon icon="heroicons:code-bracket" className='size-10 text-brand-secondary-700' />
                            </span>
                            <h3 className='text-lg font-medium text-white'>No functions yet</h3>
                            <p className='text-sm w-2/3 mb-4 text-center text-white/60'>
                                Create serverless functions that can be invoked by LLMs during chat completions.
                                Functions can call webhooks, proxy to external APIs, or run isolated code.
                            </p>
                            <Button variant='default' onClick={() => setCreateDialogOpen(true)}>
                                <div className='flex items-center gap-2'>
                                    <Iconify.Icon icon="heroicons:plus" className='size-4' />
                                    Create Function
                                </div>
                            </Button>
                        </div>
                    </div>
                ) : (
                    <FunctionsTable functions={functions} onEdit={handleEdit} />
                )}
            </div>

            <CreateFunctionDialog
                open={createDialogOpen}
                onOpenChange={setCreateDialogOpen}
            />

            <EditFunctionDialog
                open={editDialogOpen}
                onOpenChange={handleEditDialogClose}
                functionData={editingFunction}
            />
        </div>
    )
}
