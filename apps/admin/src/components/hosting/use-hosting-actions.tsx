import { useRef, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { Box, ChevronRight, Database, Globe, Rocket, type LucideIcon } from 'lucide-react'
import { ui } from '@everstack/ui'
import { DatabaseCreator, databaseCapacityNote } from '@/components/deployments/sandbox/deployments/database-controls'
import { sandboxTitle } from '@/components/deployments/sandbox/sandbox-model'
import { PublishSiteDialog } from '@/components/sites/publish-site-dialog'
import type { useHostingMap } from './use-hosting-map'

const { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } = ui
type Options = Pick<ReturnType<typeof useHostingMap>, 'access' | 'sites' | 'targets' | 'catalog'>
type Flow = 'database' | 'deployment' | 'site'
type Action = {
  kind: 'sandbox' | Flow
  icon: LucideIcon
  label: string
  description: string
  firstStep?: string
}

export function useHostingActions({ access, sites, targets, catalog }: Options) {
  const addButton = useRef<HTMLButtonElement>(null)
  const [active, setActive] = useState<{ flow: Flow; trigger: HTMLButtonElement | null }>()
  const open = (flow: Flow, trigger = addButton.current) => setActive({ flow, trigger })
  const close = () => {
    setActive(undefined)
    requestAnimationFrame(() => {
      const button = active?.trigger
      if (button?.isConnected) button.focus()
      else addButton.current?.focus()
    })
  }

  const items: Action[] = []
  const deploy = access.deploy && targets.length > 0
  const provision = access.create && catalog?.can_provision && !databaseCapacityNote(catalog)
  const publish = access.publish && sites?.hostingEnabled
  if (access.create) {
    // A deployment needs a running sandbox, even for the first app.
    const firstApp = access.deploy && !deploy
    items.push({
      kind: 'sandbox', label: 'New sandbox', icon: Box,
      firstStep: firstApp ? 'Deploy an app' : undefined,
      description: firstApp ? 'Start a sandbox, then choose New deployment.' : 'Run code in a private environment.',
    })
  }
  if (deploy) items.push({
    kind: 'deployment', label: 'New deployment', icon: Rocket,
    description: 'Deploy code from a running sandbox.',
  })
  if (provision) items.push({
    kind: 'database', label: 'New database', icon: Database,
    description: 'Create a private Postgres or Redis database.',
  })
  if (publish) items.push({
    kind: 'site', label: 'Publish site', icon: Globe,
    description: 'Upload a folder of static files to a public URL.',
  })

  const onOpenChange = (visible: boolean) => { if (!visible) close() }
  let dialog
  if (active?.flow === 'site' && publish) {
    dialog = (
      <PublishSiteDialog open onOpenChange={onOpenChange}
        baseDomain={sites.baseDomain} hostLabelSuffix={sites.hostLabelSuffix} />
    )
  } else if (active?.flow === 'database' && provision) {
    dialog = (
      <Dialog open onOpenChange={onOpenChange}>
        <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-md">
          <DialogHeader>
            <DialogTitle>New database</DialogTitle>
            <DialogDescription>Choose a database for this instance.</DialogDescription>
          </DialogHeader>
          <DatabaseCreator catalog={catalog} onClose={close} />
        </DialogContent>
      </Dialog>
    )
  } else if (active?.flow === 'deployment' && deploy) {
    dialog = (
      <Dialog open onOpenChange={onOpenChange}>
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
    )
  }
  return { items, open, addButton, dialog }
}

export type HostingActions = ReturnType<typeof useHostingActions>
