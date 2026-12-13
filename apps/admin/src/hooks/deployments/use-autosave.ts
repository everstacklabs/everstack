import { useEffect, useRef, useCallback, useState } from 'react'
import { Code, ConnectError } from '@everstack/client'
import { listWorkflows } from '@/server/workflows'
import { starters } from '@/components/deployments/studio/starters'
import { useBlocker, useNavigate } from '@tanstack/react-router'
import { useStudioStore } from '@/stores/studio-store'
import { useCreateWorkflow, useSaveWorkflowDraft } from '@/hooks/deployments/use-workflows'
import { workflowGraph } from '@/components/deployments/studio/utils/draft'

type AutosaveStatus = 'idle' | 'pending' | 'saving' | 'saved' | 'error'

function draft() {
    const { nodes, edges, name, description, viewport } = useStudioStore.getState()
    return { ...workflowGraph(nodes, edges), name, description, viewport }
}

const snapshot = () => JSON.stringify(draft())

export function useAutosave() {
    const navigate = useNavigate()
    const createWorkflow = useCreateWorkflow()
    const saveDraft = useSaveWorkflowDraft()
    const [status, setStatus] = useState<AutosaveStatus>('idle')
    const [lastSavedAt, setLastSavedAt] = useState<Date | null>(null)
    const [error, setError] = useState<Error | null>(null)
    const api = useRef({ navigate, createWorkflow, saveDraft })
    api.current = { navigate, createWorkflow, saveDraft }
    const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
    const pending = useRef<Promise<boolean> | null>(null)
    const saved = useRef('')
    const mounted = useRef(false)
    const leaving = useRef(false)

    // Share a single writer with Publish. Re-check the graph after every
    // request so an edit made during a save cannot be published one save late.
    const flush = useCallback(function flush(): Promise<boolean> {
        clearTimeout(timer.current)
        if (pending.current) return pending.current
        if (saved.current === snapshot()) return Promise.resolve(true)
        const write = async () => {
            let createdId: string | undefined
            setStatus('saving')
            setError(null)
            try {
                do {
                    const { workflowId, tenantId } = useStudioStore.getState()
                    const body = draft()
                    const create = async () => {
                        try {
                            return await api.current.createWorkflow.mutateAsync(body)
                        } catch (err) {
                            const { starterId } = useStudioStore.getState()
                            const autoName = starters().find((s) => s.id === starterId)?.name ?? 'Untitled Workflow'
                            if (!(err instanceof ConnectError && err.code === Code.AlreadyExists) || body.name !== autoName || !mounted.current) throw err
                            const names = new Set((await listWorkflows()).workflows.map((w) => w.name))
                            const current = useStudioStore.getState()
                            if (!mounted.current || current.tenantId !== tenantId || current.workflowId !== workflowId || current.name !== body.name) throw err
                            let suffix = 2
                            while (names.has(autoName + ' ' + suffix)) suffix++
                            body.name = autoName + ' ' + suffix
                            current.setName(body.name)
                            return api.current.createWorkflow.mutateAsync(body)
                        }
                    }
                    const { workflow } = workflowId
                        ? await api.current.saveDraft.mutateAsync({ id: workflowId, ...body })
                        : await create()
                    const sent = JSON.stringify(body)
                    const current = useStudioStore.getState()
                    if (!mounted.current || workflowId !== current.workflowId || tenantId !== current.tenantId) return false
                    if (!workflow?.id) throw new Error('The gateway did not confirm the save')
                    if (!workflowId) createdId = workflow.id
                    saved.current = sent
                    useStudioStore.setState({
                        workflowId: workflow.id,
                        tenantId: workflow.tenantId || tenantId,
                        enabled: current.publishedSnapshot ? current.enabled : workflow.enabled,
                        version: workflow.version,
                    })
                } while (saved.current !== snapshot())
                setLastSavedAt(new Date())
                setStatus('saved')
                if (createdId && !leaving.current) {
                    void api.current.navigate({
                        to: '/deployments/studio/$workflowId',
                        params: { workflowId: createdId },
                        replace: true,
                    })
                }
                return true
            } catch (err) {
                if (mounted.current) {
                    setError(err instanceof Error ? err : new Error(String(err)))
                    setStatus('error')
                    if (!(err instanceof ConnectError) || [Code.Unavailable, Code.DeadlineExceeded].includes(err.code)) {
                        timer.current = setTimeout(flush, 5000)
                    }
                }
                return false
            } finally {
                pending.current = null
            }
        }
        pending.current = write()
        return pending.current
    }, [])

    // Browser unload is handled separately below. In-app navigation can
    // wait for the last edit, including a save that is already in flight.
    useBlocker({
        enableBeforeUnload: false,
        shouldBlockFn: async () => {
            if (!pending.current && saved.current === snapshot()) return false
            if (leaving.current) return true
            leaving.current = true
            try {
                if (await flush()) return false
                return !window.confirm('Studio could not save your latest changes. Leave without saving them?')
            } finally {
                leaving.current = false
            }
        },
    })

    useEffect(() => {
        mounted.current = true
        saved.current = snapshot()
        const unsub = useStudioStore.subscribe((state, prev) => {
            if (state.nodes === prev.nodes && state.edges === prev.edges && state.name === prev.name &&
                state.description === prev.description && state.viewport === prev.viewport) return
            if (pending.current) return
            clearTimeout(timer.current)
            if (snapshot() === saved.current) {
                setStatus('saved')
                return
            }
            setStatus('pending')
            timer.current = setTimeout(flush, 800)
        })
        const hide = () => {
            if (document.visibilityState === 'hidden') void flush()
        }
        const leave = (event: BeforeUnloadEvent) => {
            if (pending.current || saved.current !== snapshot()) {
                void flush()
                event.preventDefault()
            }
        }
        const saveKey = (event: KeyboardEvent) => {
            if ((event.metaKey || event.ctrlKey) && event.key === 's') {
                event.preventDefault()
                void flush()
            }
        }
        document.addEventListener('visibilitychange', hide)
        window.addEventListener('beforeunload', leave)
        window.addEventListener('keydown', saveKey)
        return () => {
            unsub()
            mounted.current = false
            clearTimeout(timer.current)
            document.removeEventListener('visibilitychange', hide)
            window.removeEventListener('beforeunload', leave)
            window.removeEventListener('keydown', saveKey)
        }
    }, [flush])

    return { status, lastSavedAt, error, flush }
}
