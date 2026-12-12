import { useEffect, type ReactNode } from 'react'
import { Button } from '@everstack/ui/components'
import { ListEmpty } from './list-empty'

/** Keep load failures in the list's place and transport details in the console. */
export function ListError({ title, error, onRetry, children, retrying }: {
  retrying?: boolean
  children?: ReactNode
  title: string
  error: unknown
  onRetry: () => unknown
}) {
  useEffect(() => {
    console.error(title, error)
  }, [title, error])
  return (
    <ListEmpty
      icon="lucide:triangle-alert"
      title={title}
      action={
        <div className="flex items-center gap-2">
          <Button variant="outline" disabled={retrying} onClick={() => { void onRetry() }}>
            Try again
          </Button>
          {children}
        </div>
      }
    />
  )
}
