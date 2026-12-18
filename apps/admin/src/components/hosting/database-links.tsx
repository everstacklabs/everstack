import { Link, useLocation, useNavigate } from '@tanstack/react-router'
import { SkelBlock } from '@everstack/ui/rows'
import { ui } from '@everstack/ui'
import { Plus, Unplug } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import {
  DatabaseCreator, DatabaseLogo, databaseCapacityNote, databaseStatusText, databaseVariable,
} from '@/components/deployments/sandbox/deployments/database-controls'
import { canRedeploy } from '@/components/deployments/sandbox/deployments/release-model'
import type { AppDatabase } from '@/server/app-services'
import { AppMark } from './app-card'
import type { AppDetail, Overview } from './app-detail'
import { Retry, StateDot } from './detail-parts'
import type { AppNode } from './map-model'
import { resourceId } from './hosting-search'
import { ResourceLink } from './resource-link'

const { Dialog, DialogContent, DialogTitle, DialogDescription } = ui

function Connection({ sandboxId, db, name, icon, change, inverse = false }: {
  sandboxId: string; db: AppDatabase; name: string; icon: ReactNode; change: boolean; inverse?: boolean
}) {
  const linked = db.linked_apps.includes(sandboxId)
  const ready = db.status === 'ready' && !db.purge_after
  const variable = databaseVariable(db.kind)
  const resource = inverse ? { kind: 'app', id: sandboxId } as const : { kind: 'database', id: db.id } as const
  return (
    <div className="hd-connection">
      <ResourceLink resource={resource} className="hd-link flex min-w-0 flex-1 items-center gap-[11px]">
        {icon}
        <span className="grid min-w-0">
          <span className="truncate text-sm leading-[19px] font-medium text-brand-main-50">{name}</span>
          <span className="hd-meta truncate">
            {linked ? <>{inverse && 'Reads '}<code className="text-[11px]">{variable}</code></>
              : ready ? 'Not connected' : databaseStatusText[db.status]}
          </span>
        </span>
      </ResourceLink>
      {linked && <StateDot label={ready ? 'Connected' : databaseStatusText[db.status]} positive={ready} />}
      {change && (linked || ready) && (
        <Link className={linked ? 'hd-icon -mx-1.5' : 'hosting-control'}
          to="/hosting/apps/$sandboxId" state params={{ sandboxId }}
          search={linked ? { tab: 'variables', disconnect: db.id } : { tab: 'variables', database: db.id }}>
          {linked ? <><Unplug size={15} aria-hidden /><span className="sr-only">Disconnect {name}</span></>
            : <>Connect<span className="sr-only"> {name}</span></>}
        </Link>
      )}
    </div>
  )
}

function Skeleton() {
  return <div role="status" aria-label="Loading connections" className="grid gap-3 py-2">
    <SkelBlock className="h-10" /><SkelBlock className="h-10" />
  </div>
}

export function Uses({ detail }: { detail: AppDetail }) {
  const { node, data, capabilities, current, deploy } = detail
  const { catalog, scope } = data
  const [creating, setCreating] = useState(false)
  const navigate = useNavigate()
  if (data.databaseError) return <Retry onRetry={data.retryFailed}>Couldn’t load databases.</Retry>
  if (data.databasesPending) return <Skeleton />
  if (!catalog) return null
  const canLink = !!(deploy && capabilities.appServices && catalog.can_link && current && canRedeploy(current))
  const canCreate = canLink && data.access.create && catalog.can_provision && !databaseCapacityNote(catalog)
  const services = catalog.services.filter((db) =>
    db.linked_apps.includes(node.id) || (canLink && scope.editDatabase(db.id) && !db.purge_after))
  return (
    <section>
      <h2>Uses</h2>
      {services.map((db) => (
        <Connection key={db.id} sandboxId={node.id} db={db} name={db.name}
          icon={<DatabaseLogo kind={db.kind} className="size-[22px]" />}
          change={canLink && scope.editDatabase(db.id)} />
      ))}
      {!services.length && <p className="hd-meta">No databases connected.</p>}
      {canCreate && (
        <>
          <button className="hosting-control mt-3" type="button" onClick={() => setCreating(true)}>
            <Plus aria-hidden size={14} />{services.length ? 'Connect another' : 'New database'}
          </button>
          <Dialog open={creating} onOpenChange={setCreating}>
            <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-md">
              <DialogTitle>New database</DialogTitle>
              <DialogDescription>Create a database, then review the connection in Variables.</DialogDescription>
              <DatabaseCreator catalog={catalog} onClose={() => setCreating(false)}
                existing={node.databases.map((db) => databaseVariable(db.kind))}
                onLink={({ id }) => {
                  setCreating(false)
                  void navigate({ to: '/hosting/apps/$sandboxId', state: true, params: { sandboxId: node.id },
                    search: { tab: 'variables', database: id } })
                }} />
            </DialogContent>
          </Dialog>
        </>
      )}
    </section>
  )
}

export function UsedBy({ data, db, placements }: { data: Overview; db: AppDatabase; placements?: AppNode[] }) {
  const { map, scope, catalog } = data
  const heading = useRef<HTMLHeadingElement>(null)
  const hash = useLocation({ select: (location) => location.hash })
  useEffect(() => {
    if (hash !== 'connect') return
    heading.current?.focus({ preventScroll: true })
    heading.current?.scrollIntoView({ block: 'start' })
  }, [hash])
  const link = catalog?.can_link && scope.editDatabase(db.id)
  const eligible = (app: typeof map.apps[number]) => {
    const caps = data.appTools.get(app.id)
    return !!(link && caps?.appServices && (!app.worker || caps.workers) &&
      (app.status === 'Unpublished' || (app.release?.linkable && data.targets.some((box) => box.id === app.id))))
  }
  const apps = map.apps.filter((app) => db.linked_apps.includes(app.id) || (!placements && eligible(app)))
  const available = placements && map.apps.filter((app) => !db.linked_apps.includes(app.id) && eligible(app))
  const missing = [...new Set(db.linked_apps)].filter((id) => !apps.some((item) => item.id === id))
  const connection = (app: AppNode) => (
    <Connection key={app.id} inverse sandboxId={app.id} db={db} name={app.name}
      icon={<AppMark app={app} className="size-[22px]" />} change={eligible(app)} />
  )
  return (
    <section>
      <h2 ref={heading} id="connect" tabIndex={-1} className="scroll-mt-4">Used by</h2>
      {apps.map(connection)}
      {data.loading || data.appsPending || data.toolsPending ? <Skeleton /> : (
        <>
          {missing.map((id) => {
            if (!resourceId(id)) return null
            const app = placements?.find((item) => item.id === id)
            return <Connection key={id} inverse sandboxId={id} db={db} name={app?.name ?? id}
              icon={app ? <AppMark app={app} className="size-[22px]" /> :
                <span className="size-[22px] text-center">{id.slice(0, 1).toUpperCase()}</span>}
              change={false} />
          })}
          {data.inventoryError || data.toolsError || map.sandboxes.some((row) => row.failed)
            ? <Retry onRetry={data.retryFailed}>Couldn’t load every app.</Retry>
            : !apps.length && !missing.length && <p className="hd-meta">No apps connected.</p>}
          {!!available?.length && <details className="mt-2">
            <summary className="hd-link w-fit cursor-pointer">Connect another app</summary>
            {available.map(connection)}
          </details>}
        </>
      )}
    </section>
  )
}
