import { useEffect, useState } from 'react'
import { sandboxAppVariables, SandboxAppError, type AppVariableInput, type AppVariables } from '@/server/sandbox-app'
import { variablePlan, type VariableEdits, type VariableRow } from './variable-model'
import { useDatabases } from './use-databases'

/** The version and its edits stay paired for the lifetime of this form. No background rebasing. */
export function useAppVariables(sandboxId: string, enabled: boolean, servicesEnabled = false, linkDatabase?: string) {
  const databases = useDatabases(enabled && servicesEnabled)
  const [saved, setSaved] = useState<AppVariables>()
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [edits, setEdits] = useState<VariableEdits>(() => new Map())
  const [editor, setEditor] = useState<VariableRow | 'add' | 'paste' | 'database' | null>(
    servicesEnabled && linkDatabase ? 'database' : null,
  )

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
  const unready = linked.find(({ variable }) => !databases.data?.services.some((db) =>
    db.id === variable.service_id && db.status === 'ready' && !db.purge_after &&
    (db.kind === 'postgres' ? 'DATABASE_URL' : 'REDIS_URL') === variable.name))
  const databaseProblem = linked.length > 0 && (
    (!servicesEnabled && 'Database links are unavailable in this instance.') ||
    (databases.isLoading && 'Checking linked databases…') ||
    ((databases.error || !databases.data?.can_link) && 'Couldn’t verify access to linked databases.') ||
    (unready && `The database for ${unready.variable.name} must be ready before deploying.`)
  )
  const problem = !enabled ? '' : error || (!saved && 'Loading variables…') ||
    (editor && 'Stage or cancel the variable edit first.') || plan?.problem || databaseProblem || ''

  return {
    saved, error, reload, problem, editor, setEditor, stage, undo, servicesEnabled, databases, linkDatabase,
    remove: (name: string) => setEdits(new Map(edits).set(name, null)),
    rows: plan?.rows ?? [],
    count: plan?.count ?? 0,
    patch: enabled ? plan?.patch : undefined,
  }
}

export type AppVariablesForm = ReturnType<typeof useAppVariables>
