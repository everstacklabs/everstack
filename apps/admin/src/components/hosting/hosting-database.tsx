import { Link, useLocation } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import { SkelBlock } from '@everstack/ui/rows'
import { Check, Copy, Lock, RefreshCw } from 'lucide-react'
import { DatabaseLogo, databaseStatusText } from '@/components/deployments/sandbox/deployments/database-controls'
import { DatabaseItem } from '@/components/deployments/sandbox/deployments/database-services'
import { replayBlock, replayMask } from '@/lib/replay-privacy'
import { probeDatabase, type AppDatabase, type DatabaseCatalog } from '@/server/app-services'
import type { Overview } from './app-detail'
import { DatabaseInspector } from './database-inspector'
import { UsedBy } from './database-links'
import { DetailHeading, DetailLoading, DetailMessage, DetailTabs, Retry, Setting, StateDot } from './detail-parts'
import { InventoryPages } from './hosting-header'
import { PAGE_SIZE } from './inventory'
import { resourceId, type DatabaseTab } from './hosting-search'
import { useDetailProject, usePublishDetail, type ProjectService } from './project-navigation'
import { LockedTab, ReadOnlyBar, ServiceFrame } from './service-frame'
import { ServiceSettings, webOnlySource } from './service-settings'
import { HostingEstimate, legacyDatabaseItem, useHostingPrices } from './hosting-prices'
import { hostingInfo } from './map-facts'
import { useHostingMap } from './use-hosting-map'
import { useRefreshProduction } from './use-projects'
import './hosting-database.css'

function CopyCommand({ command }: { command: string }) {
  const [state, setState] = useState<'Copy' | 'Copied' | 'Retry'>('Copy')
  useEffect(() => {
    if (state !== 'Copied') return
    const timeout = window.setTimeout(() => setState('Copy'), 1800)
    return () => window.clearTimeout(timeout)
  }, [state])
  return (
    <div className="hd-command">
      <code>{command}</code>
      <button type="button" aria-label={command.includes(' proxy ') ? 'Copy proxy command' : 'Copy connect command'} onClick={async () => {
        try {
          await navigator.clipboard.writeText(command)
          setState('Copied')
        } catch {
          setState('Retry')
        }
      }}>
        {state === 'Copied' ? <Check aria-hidden size={14} /> : <Copy aria-hidden size={14} />}
        <span aria-live="polite">{state}</span>
      </button>
    </div>
  )
}

function Computer({ db }: { db: AppDatabase }) {
  if (!/^[a-z][a-z0-9-]{0,46}[a-z0-9]$/.test(db.name)) return null
  const postgres = db.kind === 'postgres'
  return (
    <section className="hd-computer" {...replayBlock}>
      <h2>From your computer</h2>
      <CopyCommand command={'evs database connect ' + db.name} />
      <CopyCommand command={'evs database proxy ' + db.name + ' --port ' + (postgres ? '5433' : '6380')} />
      <p className="hd-meta">The first opens {postgres ? 'psql' : 'redis-cli'}. The second gives a desktop app a local address, with a password that ends with the session.</p>
    </section>
  )
}

function Probe({ id }: { id: string }) {
  const controller = useRef<AbortController | null>(null)
  const [state, setState] = useState<'checking' | 'failed' | 'ok'>()
  useEffect(() => () => controller.current?.abort(), [])
  const check = async () => {
    if (state === 'checking') return
    const request = new AbortController()
    controller.current = request
    setState('checking')
    try {
      await probeDatabase(id, request.signal)
      if (!request.signal.aborted) setState('ok')
    } catch {
      if (!request.signal.aborted) setState('failed')
    }
  }
  return (
    <Setting label="Connection" detail={<span role="status">{state === 'ok' ? 'Connected' :
      state === 'failed' ? 'Couldn’t reach this database.' : 'Check the database from this instance.'}</span>}>
      <button className="hosting-control" type="button" onClick={check}>
        {state === 'checking' ? 'Checking…' : state === 'failed' ? 'Try again' : 'Test connection'}
      </button>
    </Setting>
  )
}

function Settings({ db, catalog, data, connect }: {
  db: AppDatabase; catalog: DatabaseCatalog; data: Overview; connect: boolean
}) {
  const { scope } = data
  const edit = scope.editDatabase(db.id)
  const permissions = {
    ...catalog, can_delete: edit && scope.remove && catalog.can_delete,
    can_provision: edit && data.access.create && catalog.can_provision,
  }
  return (
    <div className="-mt-5">
      <Setting label="Space" detail="Allocated storage">{catalog.storage_gib} GiB</Setting>
      <Setting label="Engine">{db.kind === 'postgres' ? 'Postgres' : 'Redis'}</Setting>
      {connect && <Probe id={db.id} />}
      <div className="hd-section mt-9" {...replayBlock}>
        <DatabaseItem database={db} catalog={permissions} selected={false}
          renderActions={(actions) => (
            <div className="pt-3">
              {actions && (
                <>
                  <h2 className="hd-title">{db.purge_after ? 'Restore' : 'Delete'} {db.name}</h2>
                  {!db.purge_after && <p className="hd-meta mb-3">You have seven days to restore it after deletion.</p>}
                  {actions}
                </>
              )}
              {!!db.linked_apps.length && <h2 className="hd-title">Connections</h2>}
            </div>
          )}
          renderLink={(id) => resourceId(id) && (
            <Link key={id} className="hd-link" to="/hosting/apps/$sandboxId" state params={{ sandboxId: id }}>
              {data.map.apps.find((app) => app.id === id)?.name || id}
            </Link>
          )} />
      </div>
    </div>
  )
}

function DatabaseSettings({ db, catalog, data, service }: {
  db: AppDatabase; catalog: DatabaseCatalog; data: Overview; service: ProjectService
}) {
  const refresh = useRefreshProduction(service.environment.project.slug)
  const book = useHostingPrices()
  const edit = data.scope.editDatabase(db.id)
  const linked = db.linked_apps.length > 0
  const restore = !!db.purge_after
  const permissions = {
    ...catalog, can_delete: edit && data.scope.remove && catalog.can_delete,
    can_provision: edit && data.access.create && catalog.can_provision,
  }
  const label = (restore ? 'Restore ' : 'Delete ') + service.item.name
  return (
    <ServiceSettings sections={[
      { title: 'Size', rows: [
        { label: 'Size', detail: catalog.storage_gib + ' GiB of allocated storage', soon: true },
        { label: 'Version', detail: db.kind === 'postgres' ? 'Postgres' : 'Redis', soon: true },
      ], footer: !restore && book && <div className="pt-2">
        <HostingEstimate book={book} title="For the whole database"
          items={[legacyDatabaseItem(db.id, db.kind, catalog.storage_gib)]} />
      </div> },
      { title: 'Networking', rows: [
        { label: 'Private address', detail: 'Connected apps receive a private URL at runtime.',
          field: <Link className="hosting-control" to="/hosting/databases/$databaseId" state
            params={{ databaseId: db.id }} search={{ tab: 'connect' }}>Manage connections</Link> },
        { label: 'Reach it from outside Everstack', detail: 'Public access is off.', soon: true },
      ] },
      { title: 'Backups', rows: [
        { label: 'How often', detail: 'Schedule database backups.', soon: true },
        { label: 'Keep for', detail: 'Choose how long backups are kept.', soon: true },
        { label: 'Restore to a point in time', soon: true },
      ] },
      webOnlySource,
      { title: label, rows: [{
        label, rule: 'Only owners and admins can change Production databases.',
        detail: linked ? 'Disconnect all saved and live links first.' : restore ? 'This database is awaiting deletion.' :
          'You can bring it back for seven days after deletion.',
        field: <DatabaseItem database={db} selected={false} catalog={permissions} onChanged={refresh} renderActions={(actions) => actions ??
          <button type="button" disabled className="hosting-control">{restore ? 'Restore' : 'Delete'}</button>}
          renderLink={(id) => <Link key={id} to="/hosting/apps/$sandboxId" state params={{ sandboxId: id }} className="hd-link">
            {service.model.map.apps.find((app) => app.id === id)?.name ?? id}
          </Link>} />,
      }] },
    ]} />
  )
}

export function HostingDatabase({ databaseId, tab }: { databaseId: string; tab?: DatabaseTab }) {
  const [appPage, setAppPage] = useState(0)
  const project = useDetailProject('database', databaseId)
  const service = project?.service
  const hash = useLocation({ select: (location) => location.hash })
  const active = tab ?? (hash === 'connect' ? 'connect' : undefined)
  const data = useHostingMap(appPage, {
    project: project?.info, readOnly: !!project && !service?.caps.production, connections: active === 'connect',
  })
  const { scope, access, catalog } = data
  const db = catalog?.services.find((item) => item.id === databaseId)
  const [refresh, setRefresh] = useState(0)
  const palette = usePublishDetail({ ...hostingInfo(data), active: 'stores', crumb: db?.name, sites: data.showSites,
    crumbMark: service && db && <DatabaseLogo kind={db.kind} className="size-4" /> }, project)
  if (scope.query.isPending || data.databasesPending || (project && !service)) return <DetailLoading kind="Database" tab={tab} />
  if (data.accessError) return <DetailMessage title="Couldn’t check your access" retry={data.retryAccess} />
  if (!access.sandboxes) return <DetailMessage title="You don’t have access to this database" />
  if (data.databaseError) return <DetailMessage title="Couldn’t load databases" retry={data.retryFailed} />
  if (!data.showDatabases) return <DetailMessage title="Databases are off for this instance" />
  if (!resourceId(databaseId) || !catalog || !db || (service && service.item.kind !== db.kind)) {
    return <DetailMessage title="Database not found">It may have been removed from this instance.</DetailMessage>
  }
  const ready = db.status === 'ready' && !db.purge_after
  const connect = ready && catalog.can_connect === true && scope.editDatabase(db.id)
  const checking = access.deploy && scope.policy.isPending
  const status = databaseStatusText[db.status]
  const state = <StateDot label={status} positive={ready} negative={db.status === 'error' || db.status === 'storage_error'} />
  const inspector = checking ? <SkelBlock className="h-60" /> : connect ? (
    <DatabaseInspector key={refresh} db={db} project={!!service} />
  ) : (
    <div className="hd-empty hd-box min-h-60">
      {ready ? 'You need connection access to view data.' :
        db.purge_after ? 'This database is awaiting deletion.' : 'Data is available when the database is ready.'}
      {db.purge_after && <Link className="hd-link" to="/hosting/databases/$databaseId" state
        params={{ databaseId }} search={{ tab: 'settings' }}>View retention details</Link>}
    </div>
  )
  const connections = (
    <div>
      <UsedBy data={data} db={db} placements={service?.model.map.apps} />
      <InventoryPages label={service ? 'Apps' : 'Sandboxes'} page={appPage} next={(appPage + 1) * PAGE_SIZE < (data.total ?? 0)}
        total={data.total} onPage={setAppPage} />
    </div>
  )
  if (service) {
    const postgres = db.kind === 'postgres'
    const section = (value: DatabaseTab, name: string) => (
      <Link to="/hosting/databases/$databaseId" state params={{ databaseId }} search={{ tab: value }}
        activeOptions={{ exact: true, explicitUndefined: true }}
        aria-current={active === value ? 'page' : undefined} data-tab-on={active === value ? '' : undefined}>{name}</Link>
    )
    return (
      <ServiceFrame service={service} mark={<DatabaseLogo kind={db.kind} className="size-7" />}
        status={state} address={<span className="hd-address"><Lock size={13} aria-hidden />Private, {postgres ? 'Postgres' : 'Redis'}, {catalog.storage_gib} GiB</span>}
        action={!active && connect && <button type="button" className="hosting-control" onClick={() => setRefresh((value) => value + 1)}>
          <RefreshCw aria-hidden size={14} />Refresh data
        </button>}>
        <DetailTabs active={active ?? 'data'} center={!!service}>
          {section(undefined, 'Data')}
          {postgres && <LockedTab name="Query" />}
          {section('connect', 'Connect')}
          <LockedTab name="Backups" />
          <LockedTab name="Usage" />
          {section('settings', 'Settings')}
        </DetailTabs>
        {access.deploy && scope.policy.isError && <Retry onRetry={scope.policy.refetch}>Couldn’t check production access.</Retry>}
        {!checking && !scope.editDatabase(db.id) && <ReadOnlyBar />}
        {active === 'settings' ? <DatabaseSettings db={db} catalog={catalog} data={data} service={service} /> :
          active === 'connect' ? (
            <div className="hd-rail service-connect">
              {connections}
              <section>
                <h2>Address</h2>
                <div role="group" aria-label="Address" className="flex flex-wrap gap-2">
                  {['Private', 'Public'].map((kind) => <button type="button" key={kind} className="hosting-control" disabled>
                    {kind} <span className="hd-meta">Coming soon</span>
                  </button>)}
                </div>
                <p className="hd-meta mt-2">Connected apps receive the private URL at runtime. The gateway keeps the password hidden.</p>
              </section>
              {connect ? <><Computer db={db} /><Probe id={db.id} /></> :
                <p className="hd-meta">{ready ? 'Connection access is required to connect from your computer.' : 'Connections require a ready database.'}</p>}
            </div>
          ) : inspector}
        {palette}
      </ServiceFrame>
    )
  }
  return (
    <div className="hosting-page hd-page" {...replayMask}>
      <DetailHeading name={db.name} mark={<DatabaseLogo kind={db.kind} className="size-7" />}
        status={state}
        actions={!tab && connect && (
          <button type="button" className="hd-icon" aria-label="Refresh data" onClick={() => setRefresh((value) => value + 1)}>
            <RefreshCw aria-hidden size={15} />
          </button>
        )}>
        <span>{db.kind === 'postgres' ? 'Postgres' : 'Redis'}, {catalog.storage_gib} GiB</span>
      </DetailHeading>
      <DetailTabs active={tab ?? 'data'}>
        {([undefined, 'settings'] as const).map((key) => (
          <Link key={key ?? 'data'} to="/hosting/databases/$databaseId" state params={{ databaseId }} search={{ tab: key }}
            activeOptions={{ exact: true, explicitUndefined: true }} aria-current={tab === key ? 'page' : undefined}
            data-tab-on={tab === key ? '' : undefined}>
            {key ? 'Settings' : 'Data'}
          </Link>
        ))}
      </DetailTabs>
      {access.deploy && scope.policy.isError && <Retry onRetry={scope.policy.refetch}>Couldn’t check production access.</Retry>}
      {tab === 'settings' ? <Settings db={db} catalog={catalog} data={data} connect={connect} /> : (
        <div className="hd-columns">
          {inspector}
          <aside className="hd-rail">
            {connections}
            {connect && <Computer db={db} />}
          </aside>
        </div>
      )}
    </div>
  )
}
