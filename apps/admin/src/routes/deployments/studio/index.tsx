import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useWorkflows } from '@/hooks/deployments/use-workflows'
import { WorkflowsTable } from '@/components/deployments/studio/list/workflows-table'
import { Iconify } from '@everstack/ui/icons'
import { Button, Loader } from '@everstack/ui/components'

export const Route = createFileRoute('/deployments/studio/')({
    component: StudioListPage,
})

function StudioListPage() {
    const { data: workflows = [], isLoading, error } = useWorkflows()
    const navigate = useNavigate()

    return (
        <div className='flex flex-col h-full w-full'>
            <div className='min-h-0 h-full justify-center items-center overflow-hidden flex flex-col'>
                {isLoading ? (
                    <div className='flex-1 flex items-center justify-center text-white/70'>
                        <Loader loaderText='Loading workflows...' />
                    </div>
                ) : error ? (
                    <div className='flex-1 flex items-center justify-center text-red-400'>
                        Error loading workflows: {error.message}
                    </div>
                ) : workflows.length === 0 ? (
                    <div className='flex-1 flex flex-col h-full items-center justify-center text-white/70 gap-4'>
                        <div className='text-center flex flex-col justify-center items-center space-y-2'>
                            <span className='bg-brand-secondary-200 rounded-md p-2 inline-block mb-4'>
                                <Iconify.Icon icon="heroicons:rectangle-group" className='size-10 text-brand-secondary-700' />
                            </span>
                            <h3 className='text-lg font-medium text-white'>No workflows yet</h3>
                            <p className='text-sm w-2/3 mb-4 text-center text-white/60'>
                                Create visual workflows to orchestrate your AI gateway pipeline with drag-and-drop nodes.
                            </p>
                            <Button variant='default' onClick={() => navigate({ to: '/deployments/studio/new' })}>
                                <div className='flex items-center gap-2'>
                                    <Iconify.Icon icon="heroicons:plus" className='size-4' />
                                    Create Workflow
                                </div>
                            </Button>
                        </div>
                    </div>
                ) : (
                    <WorkflowsTable workflows={workflows} />
                )}
            </div>
        </div>
    )
}
