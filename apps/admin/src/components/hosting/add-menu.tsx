import { useRef, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { Box, ChevronRight, Database, Globe, Plus, Rocket } from 'lucide-react'
import { ui } from '@everstack/ui'
import { DatabaseCreator, databaseCapacityNote } from '@/components/deployments/sandbox/deployments/database-controls'
import { sandboxTitle } from '@/components/deployments/sandbox/sandbox-model'
import { PublishSiteDialog } from '@/components/sites/publish-site-dialog'
import type { useHostingMap } from './use-hosting-map'

const {
  Button, DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger,
  Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle,
} = ui
type AddOptions = Pick<ReturnType<typeof useHostingMap>, 'access' | 'sites' | 'targets' | 'catalog'>
type Flow = 'database' | 'deployment' | 'site'

export function AddMenu({ access, sites, targets, catalog }: AddOptions) {
  const [flow, setFlow] = useState<Flow>()
  const trigger = useRef<HTMLButtonElement>(null)
  const provision = access.create && catalog?.can_provision && !databaseCapacityNote(catalog)
  const publish = access.publish && sites?.hostingEnabled
  const deploy = access.deploy && targets.length > 0
  if (!access.create && !provision && !publish && !deploy) return null

  const close = () => {
    setFlow(undefined)
    requestAnimationFrame(() => trigger.current?.focus())
  }
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="outline" size="sm" ref={trigger} className="h-7 gap-1.5 px-2.5 text-[13px] data-[state=open]:bg-[var(--es-press)]">
            <Plus aria-hidden className="size-3.5" />Add
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" sideOffset={6} className="min-w-52" onCloseAutoFocus={(event) => { if (flow) event.preventDefault() }}>
          {access.create && (
            <DropdownMenuItem asChild>
              <Link to="/deployments/sandboxes/new" search={{ advanced: false }}><Box aria-hidden />New sandbox</Link>
            </DropdownMenuItem>
          )}
          {deploy && (
            <DropdownMenuItem onSelect={() => setFlow('deployment')}>
              <Rocket aria-hidden />New deployment
            </DropdownMenuItem>
          )}
          {provision && (
            <DropdownMenuItem onSelect={() => setFlow('database')}>
              <Database aria-hidden />New database
            </DropdownMenuItem>
          )}
          {publish && (
            <DropdownMenuItem onSelect={() => setFlow('site')}>
              <Globe aria-hidden />Publish site
            </DropdownMenuItem>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      {publish && (
        <PublishSiteDialog open={flow === 'site'} onOpenChange={(open) => { if (!open) close() }}
          baseDomain={sites.baseDomain} hostLabelSuffix={sites.hostLabelSuffix} />
      )}
      {provision && (
        <Dialog open={flow === 'database'} onOpenChange={(open) => { if (!open) close() }}>
          <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-md">
            <DialogHeader>
              <DialogTitle>New database</DialogTitle>
              <DialogDescription>Choose a database for this instance.</DialogDescription>
            </DialogHeader>
            <DatabaseCreator catalog={catalog} onClose={close} />
          </DialogContent>
        </Dialog>
      )}
      {deploy && (
        <Dialog open={flow === 'deployment'} onOpenChange={(open) => { if (!open) close() }}>
          <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-md">
            <DialogHeader>
              <DialogTitle>New deployment</DialogTitle>
              <DialogDescription>Choose a running sandbox from this page.</DialogDescription>
            </DialogHeader>
            <div className="grid gap-1">
              {targets.map((box) => (
                <Link key={box.id} to="/deployments/sandboxes/$sandboxId/deployments/new" params={{ sandboxId: box.id }}
                  className="flex min-w-0 items-center gap-2.5 rounded-md px-2 py-2 text-sm text-brand-main-100 outline-none hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]">
                  <Box aria-hidden className="size-4 shrink-0 text-brand-main-300" />
                  <span className="min-w-0 flex-1 truncate">{sandboxTitle(box)}</span>
                  <ChevronRight aria-hidden className="size-3.5 shrink-0 text-brand-main-400" />
                </Link>
              ))}
            </div>
          </DialogContent>
        </Dialog>
      )}
    </>
  )
}
