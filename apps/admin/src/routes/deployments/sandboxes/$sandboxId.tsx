import { useCallback, useEffect, useState } from 'react'
import { createFileRoute, Link, Outlet, useLocation, useNavigate, useSearch } from '@tanstack/react-router'
import { ArrowLeft } from 'lucide-react'
import { z } from 'zod'
import { Folder, Maximize2, Minimize2, Monitor, SquareTerminal } from 'lucide-react'
import { ConsolePanel, ConsoleStatusSlot, type ConsolePanelKind } from '@/components/deployments/sandbox/console-panel'
import { SSHAccessDialog } from '@/components/deployments/sandbox/ssh-access'
import { DesktopPanel, desktopEnabled } from '@/components/deployments/sandbox/desktop-panel'
import { ServerPreview } from '@/components/deployments/sandbox/server-preview'
import { useSandboxContext } from '@/components/deployments/sandbox/sandbox-context'
import { isSandboxRunning } from '@/components/deployments/sandbox/lifecycle'
import { FilesTab, SandboxProvider, ShellTab } from '@/components/deployments/sandbox'
import { ConsoleState } from '@/components/deployments/sandbox/console-state'
import { DeploymentsMenu } from '@/components/deployments/sandbox/deployments/deployments-menu'
import { DeploymentsTools } from '@/components/deployments/sandbox/deployments/deployments-tools'
import { useDeployCapabilities } from '@/components/deployments/sandbox/deployments/use-deployments'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { useSandboxInstance } from '@/hooks/deployments/use-sandbox'
import { SandboxSwitcher } from '@/components/deployments/sandbox/sandbox-switcher'
import { SandboxActions } from '@/components/deployments/sandbox/sandbox-actions'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PrimaryAction, QUIET_BUTTON, QuietIconButton, ToolbarDivider } from '@/components/layout/shell/toolbar-controls'
import { cn } from '@/lib/utils'

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId')({
  validateSearch: z.object({
    tab: z.string().optional(),
    files: z.string().optional(),
    // 'shell' is what older links carry for "no panel".
    panel: z.enum(['files', 'shell', 'preview', 'desktop']).optional(),
    port: z.coerce.number().int().min(1).max(65535).optional().catch(undefined),
  }),
  component: SandboxDetailPage,
})

function SandboxDetailPage() {
  const { sandboxId } = Route.useParams()
  return <SandboxWorkspace key={sandboxId} sandboxId={sandboxId} />
}

/** Which side panel the address asks for, if any. */
function useConsolePanel() {
  const { files, panel, port } = Route.useSearch()
  const navigate = Route.useNavigate()
  const open: ConsolePanelKind | undefined = panel === 'files' || panel === 'preview' || panel === 'desktop' ? panel : panel === undefined && files ? 'files' : undefined
  const show = useCallback((next: ConsolePanelKind | undefined) => {
    void navigate({ search: (prev) => ({ ...prev, panel: next, files: undefined, port: undefined }), replace: true })
  }, [navigate])
  return { open, files, port, show }
}

function SandboxWorkspace({ sandboxId }: { sandboxId: string }) {
  const onConsole = useLocation({
    select: (location) => location.pathname.replace(/\/$/, '') === `/deployments/sandboxes/${encodeURIComponent(sandboxId)}`,
  })
  // Only attach the PTY after visiting Console, then retain it until leaving this sandbox.
  const [visitedConsole, setVisitedConsole] = useState(onConsole)
  useEffect(() => { if (onConsole) setVisitedConsole(true) }, [onConsole])
  const [fullScreen, setFullScreen] = useState(false)
  useEffect(() => { if (!onConsole) setFullScreen(false) }, [onConsole])
  // 'list' on the Deployments tab itself, 'page' on a page below it.
  const deployments = useLocation({
    select: (location) => {
      const rest = location.pathname.replace(/\/$/, '').slice(`/deployments/sandboxes/${encodeURIComponent(sandboxId)}`.length)
      return rest === '/deployments' ? 'list' : rest.startsWith('/deployments/') ? 'page' : undefined
    },
  })
  return (
    <SandboxProvider pinned initialSandboxId={sandboxId}>
      <SandboxSwitcher sandboxId={sandboxId} />
      <PageTabsTrailing>
        <div className="flex flex-wrap items-center justify-end gap-1">
          {onConsole && <ConsoleTools sandboxId={sandboxId} onFullScreen={() => setFullScreen(true)} />}
          {deployments === 'list' && <DeploymentsListTools sandboxId={sandboxId} />}
          {deployments === 'page' && <DeploymentsBack sandboxId={sandboxId} />}
          <SandboxActions sandboxId={sandboxId} />
        </div>
      </PageTabsTrailing>
      {(onConsole || visitedConsole) && (
        <div className={onConsole ? 'flex min-h-0 flex-1 flex-col overflow-hidden' : 'hidden'}>
          <ConsoleWorkspace visible={onConsole} fullScreen={fullScreen} onExitFullScreen={() => setFullScreen(false)} />
        </div>
      )}
      <Outlet />
    </SandboxProvider>
  )
}

/**
 * The Deployments list's controls and its one primary action. They sit in
 * this route's tab row, before the sandbox's own actions; the list's search
 * lives in its URL. New deployment is a page, not a dialog.
 */
function DeploymentsListTools({ sandboxId }: { sandboxId: string }) {
  const { q = '', show } = useSearch({ from: '/deployments/sandboxes/$sandboxId/deployments/', shouldThrow: false }) ?? {}
  const navigate = useNavigate()
  const { instances } = useSandboxContext()
  const instance = instances.find((item) => item.id === sandboxId)
  const canEdit = usePermissions().can('resource:edit')
  const capabilities = useDeployCapabilities(sandboxId)
  const to = '/deployments/sandboxes/$sandboxId/deployments' as const
  return <>
    <DeploymentsTools
      query={q}
      show={show}
      onQuery={(value) => void navigate({ to, params: { sandboxId }, search: (prev) => ({ ...prev, q: value || undefined }), replace: true })}
      onShow={(value) => void navigate({ to, params: { sandboxId }, search: (prev) => ({ ...prev, show: value }), replace: true })}
    />
    {canEdit && capabilities.data?.enabled && (
      <PrimaryAction
        compact
        className="h-7 text-[13px]"
        label="New deployment"
        // Start is the row's primary action while the sandbox is stopped.
        variant={instance && !isSandboxRunning(instance) ? 'outline' : 'default'}
        onClick={() => void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments/new', params: { sandboxId } })}
      />
    )}
    {capabilities.data?.enabled && (
      <DeploymentsMenu
        sandboxId={sandboxId}
        onVariables={capabilities.data.variables ? () => void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments/variables', params: { sandboxId } }) : undefined}
        onDomain={() => void navigate({ to: '/deployments/sandboxes/$sandboxId/deployments/domain', params: { sandboxId } })}
      />
    )}
    <ToolbarDivider />
  </>
}

/** On a page below the Deployments tab: the way back to the list. */
function DeploymentsBack({ sandboxId }: { sandboxId: string }) {
  return <>
    <Link to="/deployments/sandboxes/$sandboxId/deployments" params={{ sandboxId }} className={QUIET_BUTTON}>
      <ArrowLeft aria-hidden className="size-3.5" />
      All deployments
    </Link>
    <ToolbarDivider />
  </>
}

/** The console's own actions, in the tab row with the page's others: files, SSH, full screen. Icons until used. */
function ConsoleTools({ sandboxId, onFullScreen }: { sandboxId: string; onFullScreen: () => void }) {
  const { open, show } = useConsolePanel()
  const canEdit = usePermissions().can('resource:edit')
  const [ssh, setSsh] = useState(false)
  const { instances } = useSandboxContext()
  const instance = instances.find((item) => item.id === sandboxId)
  if (!instance || !isSandboxRunning(instance)) return null
  return <>
    <QuietIconButton label="Files" pressed={open === 'files'} icon={<Folder aria-hidden className="size-4" />} onClick={() => show(open === 'files' ? undefined : 'files')} />
    {canEdit && desktopEnabled(instance) && <QuietIconButton label="Desktop" pressed={open === 'desktop'} icon={<Monitor aria-hidden className="size-4" />} onClick={() => show(open === 'desktop' ? undefined : 'desktop')} />}
    <QuietIconButton label="SSH access" icon={<SquareTerminal aria-hidden className="size-4" />} onClick={() => setSsh(true)} />
    <QuietIconButton label="Full screen" icon={<Maximize2 aria-hidden className="size-4" />} onClick={onFullScreen} />
    <ToolbarDivider />
    <SSHAccessDialog sandboxId={sandboxId} enabled open={ssh} onOpenChange={setSsh} />
  </>
}

function ConsoleWorkspace({ visible, fullScreen, onExitFullScreen }: { visible: boolean; fullScreen: boolean; onExitFullScreen: () => void }) {
  const { open, files, port, show } = useConsolePanel()
  const canEdit = usePermissions().can('resource:edit')
  const { instances, activeSandboxId, isLoading } = useSandboxContext()
  const instance = instances.find(item => item.id === activeSandboxId)
  const running = !!instance && isSandboxRunning(instance)
  // The provider counts as loaded once either the list or this sandbox's own
  // read lands. A list that arrives first without this sandbox must not read
  // as "not found" while its own read is still on the way.
  const detail = useSandboxInstance(activeSandboxId) // the provider's own query, shared
  const loading = isLoading || (!instance && detail.isLoading)
  const close = useCallback(() => show(undefined), [show])
  const [statusSlot, setStatusSlot] = useState<HTMLElement | null>(null)
  // The terminal keeps one place in the tree whether a panel is open or not
  // and whether the console is full screen or not, so none of that restarts
  // the shell. Full screen is the same element laid over the app.
  return (
    <ConsoleStatusSlot.Provider value={statusSlot}>
      <div className={cn('flex min-h-0 flex-1 flex-col overflow-hidden bg-[var(--term-bg)]', fullScreen ? 'fixed inset-0 z-40' : 'relative')}>
        <div className="relative flex min-h-0 flex-1">
          <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
            {/* Only a started sandbox has a shell. Every other state (starting,
                stopping, stopped, archived, failed, deleted) says what it is
                and offers the one action that helps; the swap is live, as the
                sandbox's state changes. */}
            {running ? <ShellTab /> : <ConsoleState instance={instance} loading={loading} />}
            {/* Esc belongs to the terminal, so leaving full screen is a button. */}
            {fullScreen && (
              <QuietIconButton
                label="Exit full screen"
                className="es-raised absolute top-2 right-2 z-10"
                icon={<Minimize2 aria-hidden className="size-4" />}
                onClick={onExitFullScreen}
              />
            )}
          </div>
          {running && open && (open !== 'desktop' || (visible && canEdit && desktopEnabled(instance))) && (
            <ConsolePanel key={open} kind={open}>
              {open === 'files'
                ? <FilesTab key={files} initialPath={files} onClose={close} />
                : open === 'desktop'
                  ? <DesktopPanel sandboxId={instance.id} onClose={close} />
                  : <ServerPreview key={port} instance={instance} initialPort={port} onClose={close} />}
            </ConsolePanel>
          )}
        </div>
        <div ref={setStatusSlot} className="shrink-0" />
      </div>
    </ConsoleStatusSlot.Provider>
  )
}
