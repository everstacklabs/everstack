import { lazy, Suspense, useState } from 'react'
import { isSandboxRunning } from '@/components/deployments/sandbox/lifecycle'
import { mintShellId } from '@/components/deployments/sandbox/shell-set'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { replayBlock } from '@/lib/replay-privacy'
import type { SandboxInstance } from '@/server/sandbox'

const Terminal = lazy(() => import('@/components/deployments/sandbox/shell-terminal')
  .then(({ ShellTerminal }) => ({ default: ShellTerminal })))

// Reattach only within this browser tab, gateway, organization, user and
// machine. The sandbox terminal owns the WebSocket and the actual PTY.
function shellId(key: string, fresh = false) {
  const next = mintShellId()
  try {
    const previous = !fresh && sessionStorage.getItem(key)
    if (previous) return previous
    sessionStorage.setItem(key, next)
  } catch { /* Storage is optional. The mounted terminal still owns its id. */ }
  return next
}

export function ServiceShell({ machine }: { machine: SandboxInstance }) {
  const key = 'everstack:hosting:shell:' + JSON.stringify([...useHostingKey(), machine.id])
  const [session, select] = useState(() => shellId(key))
  if (!isSandboxRunning(machine)) return <div className="hd-empty">Start the sandbox to open a shell.</div>
  return (
    <div className="hd-box service-shell" role="region" aria-label="Sandbox terminal" {...replayBlock}>
      <Suspense fallback={<div role="status" className="hd-empty">Opening shell…</div>}>
        <Terminal key={session} instance={machine} sandboxId={machine.id} shellSessionId={session} ordinal={1}
          visible onNewShell={() => select(shellId(key, true))} />
      </Suspense>
    </div>
  )
}
