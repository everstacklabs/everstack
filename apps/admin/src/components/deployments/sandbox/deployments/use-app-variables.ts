import { useHostingRedesign } from '@/lib/hosting-redesign'
import { createContext, useContext, useEffect, useState } from 'react'
import { sandboxAppVariables, SandboxAppError, type AppVariableInput, type AppVariables } from '@/server/sandbox-app'
import type { AppDatabase, DatabaseCatalog } from '@/server/app-services'
import { variablePlan, type VariableEdits, type VariableRow } from './variable-model'
import { useDatabases } from './use-databases'

// A Hosting page may know that some services are in a protected project.
// The sandbox editor keeps using its gateway catalog unchanged.
export const DatabaseAccess = createContext<{ create: boolean; edit: (id: string) => boolean } | undefined>(undefined)

function reference(db: AppDatabase) {
  return { name: db.kind === 'postgres' ? 'DATABASE_URL' : 'REDIS_URL', secret: true, service_id: db.id } as const
}

function checkLinks(linked: VariableRow[], catalog?: DatabaseCatalog) {
  if (!catalog?.can_link) return 'Couldn’t verify access to linked databases.'
  const unready = linked.find(({ variable }) => !catalog.services.some((db) =>
    db.id === variable.service_id && db.status === 'ready' && !db.purge_after && reference(db).name === variable.name))
  return unready ? `The database for ${unready.variable.name} must be ready before deploying.` : ''
}

/** The URL identifies a candidate only. The instance's freshly read catalog supplies every field. */
function requestedLink(id: string, saved: AppVariables, databases: ReturnType<typeof useDatabases>) {
  if (databases.error) return { state: 'error', message: 'Couldn’t verify the selected database.' } as const
  if (!databases.isFetchedAfterMount || databases.isFetching) return { state: 'loading' } as const
  if (!databases.data?.can_link) return { state: 'error', message: 'You need permission to link a database to this deployment.' } as const
  const db = databases.data.services.find((service) => service.id === id)
  if (!db || db.purge_after) return { state: 'error', message: 'The selected database is unavailable in this instance.' } as const
  if (db.status !== 'ready') return { state: 'error', message: 'The selected database must be ready before linking.' } as const
  const input = reference(db)
  const savedVariable = saved.variables.find((variable) => variable.name === input.name)
  if (!savedVariable) return { state: 'stage', input } as const
  if (savedVariable.service_id === db.id) return { state: 'linked' } as const
  return { state: 'replace', name: db.name, input } as const
}

/** The version and its edits stay paired for the lifetime of this form. No background rebasing. */
export function useAppVariables(sandboxId: string, enabled: boolean, servicesEnabled = false, databaseId?: string) {
  const redesign = useHostingRedesign()
  const access = useContext(DatabaseAccess)
  const databases = useDatabases(enabled && servicesEnabled, {
    select: access ? (catalog) => ({
      ...catalog,
      can_provision: catalog.can_provision && access.create,
      services: catalog.services.filter((db) => access.edit(db.id)),
    }) : undefined,
  })
  const [saved, setSaved] = useState<AppVariables>()
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [edits, setEdits] = useState<VariableEdits>(() => new Map())
  const [editor, setEditor] = useState<VariableRow | 'add' | 'paste' | 'database' | null>(null)
  const [requestedId, setRequestedId] = useState(databaseId)

  useEffect(() => {
    if (!enabled || saved) return
    setError('')
    const controller = new AbortController()
    const { signal } = controller
    void sandboxAppVariables(sandboxId, signal).then(
      (data) => { if (!signal.aborted) setSaved(data) },
      (cause) => {
        if (!signal.aborted) setError(cause instanceof SandboxAppError ? cause.message : 'Couldn’t load the latest variables.')
      },
    )
    return () => controller.abort()
  }, [sandboxId, enabled, saved, attempt])

  const request = requestedId && enabled && servicesEnabled && saved ? requestedLink(requestedId, saved, databases) : undefined
  // Consume the selection once. Undo and subsequent catalog refreshes must
  // never reapply the link or overwrite a value the user has since edited.
  useEffect(() => {
    if (request?.state === 'linked') return setRequestedId(undefined)
    if (request?.state !== 'stage') return
    const { input } = request
    setEdits((previous) => previous.has(input.name) ? previous : new Map(previous).set(input.name, input))
    setRequestedId(undefined)
  }, [request])

  const reload = () => {
    setEditor(null)
    setEdits(new Map())
    setSaved(undefined)
    setError('')
    setAttempt((value) => value + 1)
  }
  const stage = (entries: AppVariableInput[]) => {
    const next = new Map(edits)
    if (editor && typeof editor === 'object' && editor.state === 'added' && entries[0].name !== editor.variable.name) {
      next.delete(editor.variable.name)
    }
    for (const entry of entries) next.set(entry.name, entry)
    setEdits(next)
    setEditor(null)
  }
  const undo = (name: string) => {
    const next = new Map(edits)
    next.delete(name)
    setEdits(next)
  }
  const plan = saved && variablePlan(saved, edits)
  const linked = plan?.rows.filter(({ state, variable }) => state !== 'removed' && variable.service_id) ?? []
  const requestProblem = request && request.state !== 'linked' && (
    request.state === 'error' ? request.message :
      request.state === 'replace' ? 'Review the database replacement.' : 'Checking the selected database…'
  )
  const databaseProblem = linked.length > 0 && (
    (!servicesEnabled && 'Database links are unavailable in this instance.') ||
    (databases.isLoading && 'Checking linked databases…') ||
    checkLinks(linked, databases.error ? undefined : databases.data)
  )
  const problem = !enabled ? '' : error || (!saved && 'Loading variables…') ||
    requestProblem || (editor && 'Stage or cancel the variable edit first.') || plan?.problem || databaseProblem || ''

  // A database can be paused, deleted or lose access while the review is open.
  const verifyLinks = redesign && enabled && linked.length ? async () => {
    const latest = await databases.refetch()
    return !latest.error && !checkLinks(linked, latest.data)
  } : undefined

  return {
    saved, error, reload, problem, editor, setEditor, stage, undo, servicesEnabled, databases,
    request, verifyLinks,
    canDetach: (id: string) => !access || (access.edit(id) && databases.isSuccess &&
      databases.data.can_link && databases.data.services.some((db) => db.id === id)),
    alreadyLinked: !!databaseId && !request && !databaseProblem && linked.some(({ state, variable }) => state === 'saved' && variable.service_id === databaseId),
    dismissRequest: () => setRequestedId(undefined),
    replaceWithDatabase: () => {
      if (request?.state !== 'replace') return
      stage([request.input])
      setRequestedId(undefined)
    },
    remove: (name: string) => setEdits(new Map(edits).set(name, null)),
    rows: plan?.rows ?? [],
    count: plan?.count ?? 0,
    patch: enabled ? plan?.patch : undefined,
  }
}

export type AppVariablesForm = ReturnType<typeof useAppVariables>
