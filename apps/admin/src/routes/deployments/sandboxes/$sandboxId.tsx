import { useEffect, useState } from 'react'
import { createFileRoute, Outlet, useLocation } from '@tanstack/react-router'
import { z } from 'zod'
import { Sheet, SheetContent, SheetHeader, SheetTitle } from '@everstack/ui/components'
import { FilesTab, SandboxProvider, ShellTab } from '@/components/deployments/sandbox'
import { SandboxSwitcher } from '@/components/deployments/sandbox/sandbox-switcher'
import { SandboxActions } from '@/components/deployments/sandbox/sandbox-actions'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId')({
  validateSearch: z.object({ tab: z.string().optional(), files: z.string().optional() }),
  component: SandboxDetailPage,
})

function SandboxDetailPage() {
  const { sandboxId } = Route.useParams()
  return <SandboxWorkspace key={sandboxId} sandboxId={sandboxId} />
}

function SandboxWorkspace({ sandboxId }: { sandboxId: string }) {
  const { files } = Route.useSearch()
  const navigate = Route.useNavigate()
  const onConsole = useLocation({
    select: (location) => location.pathname.replace(/\/$/, '') === `/deployments/sandboxes/${encodeURIComponent(sandboxId)}`,
  })
  // Only attach the PTY after visiting Console, then retain it until leaving this sandbox.
  const [visitedConsole, setVisitedConsole] = useState(onConsole)
  useEffect(() => { if (onConsole) setVisitedConsole(true) }, [onConsole])
  return (
    <SandboxProvider pinned initialSandboxId={sandboxId}>
      <SandboxSwitcher sandboxId={sandboxId} />
      <PageTabsTrailing><SandboxActions sandboxId={sandboxId} /></PageTabsTrailing>
      {(onConsole || visitedConsole) && (
        <div className={onConsole ? 'flex-1 min-h-0 overflow-hidden' : 'hidden'}><ShellTab /></div>
      )}
      <Outlet />
      <Sheet open={!!files} onOpenChange={(open) => {
        if (!open) void navigate({ to: '.', search: (prev) => ({ ...prev, files: undefined }), replace: true })
      }}>
        <SheetContent aria-describedby={undefined} className="flex w-full flex-col gap-0 sm:max-w-2xl">
          <SheetHeader><SheetTitle>Files</SheetTitle></SheetHeader>
          <div className="min-h-0 flex-1"><FilesTab key={files} initialPath={files} /></div>
        </SheetContent>
      </Sheet>
    </SandboxProvider>
  )
}
