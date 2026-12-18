import { TriangleAlert } from 'lucide-react'
import { useEffect, type ReactNode } from 'react'
import { Code, ConnectError } from '@everstack/client'
import { useSignOut } from '@/hooks/auth'
import { Button } from '@everstack/ui/components'
import { ListEmpty } from './list-empty'

function SignInAgain() {
  const signOut = useSignOut()
  return <Button variant="outline" disabled={signOut.isPending} onClick={() => signOut.mutate()}>Sign in again</Button>
}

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
  const code = ConnectError.from(error).code
  const denied = code === Code.PermissionDenied
  const expired = code === Code.Unauthenticated
  return (
    <div role="alert">
      <ListEmpty
        icon={TriangleAlert}
        title={denied ? "You don't have access to this." : expired ? 'Your session ended. Sign in again to continue.' : title}
        action={denied ? undefined : expired ? <SignInAgain /> :
          <div className="flex items-center gap-2">
            <Button variant="outline" disabled={retrying} onClick={() => { void onRetry() }}>
              Try again
            </Button>
            {children}
          </div>
        }
      />
    </div>
  )
}
