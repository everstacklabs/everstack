import { useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import {
  coalesceOpenAIHistory,
  eventText,
  openAIRequest,
  OpenAIRequestError,
  type OpenAICapabilities,
  type OpenAIEvent,
  type OpenAISession,
} from '@/server/openai-agents'
import { OpenAISessionResources } from './openai-session-resources'
import { useOpenAIAgentsScope } from './openai-start-session-dialog'
import { AgentMarkdown } from './agent-markdown'

const {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  Button,
  Label,
  Textarea,
} = ui
const errorText = (error: unknown) =>
  error instanceof Error
    ? error.message
    : 'Request failed. Refresh to recover the current state.'

export function OpenAISessionDetail({
  sessionId,
  onDeleted,
}: {
  sessionId: string
  onDeleted?: () => void
}) {
  const { authenticated, scope } = useOpenAIAgentsScope()
  const cache = useQueryClient()
  const [followup, setFollowup] = useState('')
  const [deleteOpen, setDeleteOpen] = useState(false)
  const [intent, setIntent] = useState<{
    idempotency_key: string
    input: string
  } | null>(null)
  const followupRef = useRef<HTMLTextAreaElement>(null)
  const key = ['openai-agents', scope]
  const capabilities = useQuery({
    queryKey: [...key, 'capabilities'],
    queryFn: () => openAIRequest<OpenAICapabilities>('/capabilities'),
    enabled: authenticated,
    retry: false,
  })
  const detail = useQuery({
    queryKey: [...key, 'session', sessionId],
    queryFn: () =>
      openAIRequest<OpenAISession>(
        `/sessions/${encodeURIComponent(sessionId)}`,
      ),
    enabled: authenticated && !!sessionId,
    refetchInterval: 3000,
    retry: false,
  })
  const events = useQuery({
    queryKey: [...key, 'events', sessionId],
    queryFn: async () => {
      const all: OpenAIEvent[] = []
      let cursor = 0
      for (let page = 0; page < 100; page++) {
        const result = await openAIRequest<{
          data: OpenAIEvent[]
          next_cursor: number
          has_more: boolean
        }>(
          `/sessions/${encodeURIComponent(sessionId)}/events?after=${cursor}&limit=100`,
        )
        all.push(...result.data)
        if (!result.has_more) return all
        if (result.next_cursor <= cursor)
          throw new Error('History cursor did not advance. Refresh to recover.')
        cursor = result.next_cursor
      }
      throw new Error(
        'This session has more history than this view can load. Export it through the SDK.',
      )
    },
    enabled: authenticated && !!sessionId,
    refetchInterval: 3000,
    retry: false,
  })
  const control = useMutation({
    mutationFn: ({
      action,
      body,
    }: {
      action: 'input' | 'cancel' | 'delete'
      body?: unknown
    }) =>
      openAIRequest<OpenAISession>(
        `/sessions/${encodeURIComponent(sessionId)}${action === 'delete' ? '' : `/${action}`}`,
        action === 'delete' ? 'DELETE' : 'POST',
        body,
      ),
    retry: false,
    onError: (error) => {
      if (
        error instanceof OpenAIRequestError &&
        [400, 403, 404].includes(error.status)
      )
        setIntent(null)
    },
    onSuccess: (_, variables) => {
      if (variables.action === 'input') {
        setFollowup('')
        setIntent(null)
        followupRef.current?.focus()
      }
      if (variables.action === 'delete') onDeleted?.()
      void cache.invalidateQueries({ queryKey: key })
    },
  })
  const current = detail.data
  if (detail.isPending)
    return (
      <div className="flex h-full items-center justify-center text-sm text-white/55">
        Loading session…
      </div>
    )
  if (detail.error || !current)
    return (
      <Failure
        error={detail.error ?? new Error('Session not found')}
        onRetry={() => detail.refetch()}
      />
    )
}

function eventRole(event: OpenAIEvent): string {
  const item = event.payload.item
  if (
    item &&
    typeof item === 'object' &&
    'role' in item &&
    typeof item.role === 'string'
  )
    return item.role
  return typeof event.payload.role === 'string'
    ? event.payload.role
    : event.tool_failed
      ? 'tool'
      : 'unknown'
}

function eventFailure(event: OpenAIEvent): string {
  const value = event.payload.error ?? event.payload.message
  if (typeof value === 'string') return value
  if (
    value &&
    typeof value === 'object' &&
    'message' in value &&
    typeof value.message === 'string'
  )
    return value.message
  return ''
}

export function RuntimeBadge() {
  return (
    <span className="rounded bg-brand-secondary-600/20 px-1.5 py-0.5 text-[10px] font-medium text-brand-secondary-300 light:text-brand-secondary-700">
      OpenAI
    </span>
  )
}
function Failure({
  error,
  onRetry,
}: {
  error: unknown
  onRetry: () => unknown
}) {
  return (
    <div
      role="alert"
      className="flex h-full items-center justify-center gap-3 p-6 text-sm text-red-400"
    >
      <span>{errorText(error)}</span>
      <Button size="sm" variant="ghost" onClick={() => onRetry()}>
        Refresh
      </Button>
    </div>
  )
}
