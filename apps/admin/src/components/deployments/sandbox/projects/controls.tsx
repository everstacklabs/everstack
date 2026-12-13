import { useRef } from 'react'
import { useMutation } from '@tanstack/react-query'
import { projectError } from './project-utils'

export const field = 'h-8 min-w-0 max-w-full rounded-md border border-[var(--es-edge-strong)] bg-[var(--es-hover)] px-2 text-[13px] text-brand-main-100 outline-none focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] disabled:opacity-60'
export const group = 'flex min-w-0 flex-wrap items-center gap-2'
export const note = 'text-[13px] leading-5 text-brand-main-300 wrap-anywhere'
export const heading = 'text-sm font-medium text-brand-main-50 wrap-anywhere'

export type Open = (id?: string, task?: string, version?: number) => void

// Only retain the last unacknowledged intent in memory. Repeating it after
// a lost response must not create another paid task or version.
export function useProjectAction<Input, Result>(perform: (input: Input, requestId: string) => Promise<Result>, done: (result: Result) => void) {
  const pending = useRef<{ intent: string; id: string } | undefined>(undefined)
  return useMutation({
    retry: false, gcTime: 0,
    mutationFn: async (input: Input) => {
      const intent = JSON.stringify(input)
      if (intent !== pending.current?.intent) pending.current = { intent, id: crypto.randomUUID() }
      return perform(input, pending.current.id)
    },
    onSuccess: (result) => {
      pending.current = undefined
      done(result)
    },
  })
}

export function ActionError({ error }: { error: unknown }) {
  return error ? <p role="alert" className="text-[13px] text-red-400 wrap-anywhere">{projectError(error)}</p> : null
}
