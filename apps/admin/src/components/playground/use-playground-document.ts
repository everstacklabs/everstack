import { useEffect, useRef, useState } from 'react'
import { toast } from '@everstack/ui/components'
import { useUpdatePlayground } from '@/hooks/evaluations/use-playgrounds'
import {
  serializePlaygroundConfig,
  usePlaygroundStore,
} from '@/stores/playground-store'
import { usePlaygroundRunStore } from '@/stores/playground-run-store'
import type { Playground } from '@/server/playgrounds'
import { parseMessagesAttribute } from './prefill'

type Prefill = {
  model?: string
  temperature?: string
  system?: string
  user?: string
}

// The route keys this component by document. A refetch must never replace edits.
export function usePlaygroundDocument(
  doc: Playground | undefined,
  search: Prefill,
) {
  const [ready, setReady] = useState(false)
  const [status, setStatus] = useState<
    'Saved' | 'Saving…' | 'Unsaved' | 'Save failed'
  >('Saved')
  const retry = useRef(() => {})
  const { mutateAsync } = useUpdatePlayground(doc?.id ?? '')
  const [initial] = useState(() => ({
    doc,
    search,
    staged: usePlaygroundStore.getState().staged,
  }))
  useEffect(() => {
    const { doc, search, staged } = initial
    const preview = !!(
      search.user ||
      search.system ||
      search.model ||
      search.temperature ||
      staged
    )
    const store = usePlaygroundStore.getState()
    const scratch = serializePlaygroundConfig()
    if (doc) {
      store.hydrateFromConfig({
        id: doc.id,
        name: doc.name,
        config: doc.config ?? {},
      })
    } else if (preview) {
      // Never send trace, prompt library or dataset input to models left
      // over from a different comparison. Keep scratch storage intact.
      usePlaygroundStore.setState({
        ...usePlaygroundStore.getInitialState(),
        previewing: true,
        staged: undefined,
      })
      const temperature = Number(search.temperature)
      store.loadConversation(
        staged ?? {
          settings: { templating: 'none' },
          model: search.model,
          temperature: Number.isFinite(temperature) ? temperature : undefined,
          messages: [
            ...(search.system
              ? [{ role: 'system' as const, text: search.system }]
              : []),
            ...parseMessagesAttribute(search.user ?? '').filter(
              (m) => !search.system || m.role !== 'system',
            ),
          ],
        },
      )
    }
    setReady(true)
    let timer: ReturnType<typeof setTimeout> | undefined
    let revision = 0
    let mounted = true
    let pending = false
    let saving = false
    const save = () => {
      clearTimeout(timer)
      if (!doc || !pending) return
      pending = false
      saving = true
      const current = revision
      const name =
        usePlaygroundStore.getState().playgroundName?.trim() ||
        'Untitled playground'
      if (mounted) setStatus('Saving…')
      const config = serializePlaygroundConfig()
      void mutateAsync({ id: doc.id, name, config }).then(
        () => {
          if (current !== revision) return
          saving = false
          if (mounted) setStatus('Saved')
        },
        () => {
          if (current !== revision) return
          pending = true
          saving = false
          if (mounted) setStatus('Save failed')
          else toast.error('Could not save ' + name)
        },
      )
    }
    const beforeUnload = (event: BeforeUnloadEvent) => {
      if (!pending && !saving) return
      event.preventDefault()
      save()
    }
    window.addEventListener('beforeunload', beforeUnload)
    retry.current = save
    const unsubscribe = usePlaygroundStore.subscribe((next, previous) => {
      if (
        next.variants !== previous.variants ||
        next.rows !== previous.rows ||
        next.scorerConfigIds !== previous.scorerConfigIds
      ) {
        usePlaygroundRunStore.getState().reconcile()
      }
      if (!doc || next.playgroundId !== doc.id) return
      revision++
      pending = true
      setStatus('Unsaved')
      clearTimeout(timer)
      timer = setTimeout(save, 700)
    })
    return () => {
      window.removeEventListener('beforeunload', beforeUnload)
      unsubscribe()
      mounted = false
      save()
      usePlaygroundRunStore.getState().clear()
      usePlaygroundRunStore.getState().clearGrid()
      if (doc || preview)
        usePlaygroundStore.setState({
          staged: undefined,
          previewing: false,
          ...scratch,
          playgroundId: undefined,
          playgroundName: store.playgroundName,
        })
    }
  }, [initial, mutateAsync])
  return { ready, status, retry: () => retry.current() }
}
