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
                    <div className='flex-1 flex flex-col h-full items-center justify-center pb-24'>
                        <div className="relative mb-6">
                            <div className="absolute inset-0 bg-brand-secondary-500/20 rounded-full blur-xl" />
                            <div className="relative rounded-xl border border-brand-main-600 bg-brand-main-800/80 p-4">
                                <Iconify.Icon icon="heroicons:code-bracket" className="size-8 text-brand-secondary-400" />
                            </div>
                        </div>
                        <h3 className="text-base font-medium text-white mb-2">No functions yet</h3>
                        <p className="text-sm text-white/50 max-w-sm text-center leading-relaxed mb-4">
                            Create serverless functions that can be invoked by LLMs during chat completions.
                        </p>
                        <Button variant='default' onClick={() => setCreateDialogOpen(true)}>
                            <div className='flex items-center gap-2'>
                                <Iconify.Icon icon="heroicons:plus" className='size-4' />
                                Create Function
                            </div>
                        </Button>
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
