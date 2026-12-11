import { createFileRoute } from '@tanstack/react-router'
import { useMemo, useState } from 'react'
import { z } from 'zod'
import { useFunctions } from '@/hooks/deployments/use-functions'
import {
  FunctionsTable,
  CreateFunctionDialog,
  EditFunctionDialog,
} from '@/components/deployments/functions'
import { Button } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PrimaryAction, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { usePermissions } from '@/hooks/auth'
import type { Function } from '@/server/functions'

// The list is the page. Search lives in the URL, so a filtered list can be
// linked and survives Back; search and New function sit in the tab row.
const functionsSearchSchema = z.object({
  search: z.string().optional().catch(undefined),
})

export const Route = createFileRoute('/deployments/functions')({
  component: FunctionsPage,
  validateSearch: functionsSearchSchema,
})

function FunctionsPage() {
  const { search: q = '' } = Route.useSearch()
  const navigate = Route.useNavigate()
  const { can } = usePermissions()
  const { data: functions = [], isLoading, error } = useFunctions()
  const [createDialogOpen, setCreateDialogOpen] = useState(false)
  const [editDialogOpen, setEditDialogOpen] = useState(false)
  const [editingFunction, setEditingFunction] = useState<Function | null>(null)

  const create = can('resource:create') ? () => setCreateDialogOpen(true) : undefined
  const setQuery = (value: string) =>
    void navigate({ search: (prev) => ({ ...prev, search: value || undefined }), replace: true })

  const rows = useMemo(() => {
    const term = q.trim().toLowerCase()
    if (!term) return functions
    return functions.filter(
      (fn) => fn.name.toLowerCase().includes(term) || (fn.description ?? '').toLowerCase().includes(term),
    )
  }, [functions, q])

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
    <div className="flex h-full w-full flex-col">
      <PageTabsTrailing>
        {(functions.length > 0 || q) && (
          <ToolbarSearch
            value={q}
            onChange={setQuery}
            placeholder="Search functions"
            label="Search functions"
            className="max-md:w-28"
          />
        )}
        {create && <PrimaryAction label="New function" className="h-7" onClick={create} />}
      </PageTabsTrailing>

      <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
        {isLoading ? (
          <SkelRows count={5} label="Loading functions" lead="none" lines={1} meta trail="icon" flush className="es-rule-b" />
        ) : error ? (
          <ListEmpty icon="lucide:triangle-alert" title="Could not load functions">
            {error.message}
          </ListEmpty>
        ) : functions.length === 0 ? (
          <ListEmpty
            icon="hugeicons:function-square"
            title="No functions yet"
            action={create && <Button onClick={create}>New function</Button>}
          >
            A function is a tool your agents can call: a lookup, an action on one of your services, or a small data
            transform. Each works best doing one clear thing.
          </ListEmpty>
        ) : rows.length === 0 ? (
          <ListEmpty
            icon="lucide:search-x"
            title="No functions match"
            action={
              <Button variant="outline" onClick={() => setQuery('')}>
                Show all functions
              </Button>
            }
          >
            Nothing here has those words in its name or description.
          </ListEmpty>
        ) : (
          <FunctionsTable functions={rows} onEdit={handleEdit} />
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
