import { replayBlock } from '@/lib/replay-privacy'
import { useLayoutEffect, useMemo, useRef, useState, type CSSProperties } from 'react'
import { Link, useRouterState } from '@tanstack/react-router'
import { useMediaQuery } from '@everstack/ui'
import { ChevronRight, Globe, LayoutTemplate, Link as Chain, Lock, Plus, SquareDashed } from 'lucide-react'
import { databaseStatusText, databaseVariable, DatabaseLogo } from '@/components/deployments/sandbox/deployments/database-controls'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import type { AppDatabase } from '@/server/app-services'
import type { SiteComponent } from '@/server/hosting-products'
import { publicAddress } from '@/lib/hosting-address'
import type { BucketComponent, Project } from '@/server/hosting-projects'
import { AppCover, AppMark } from './app-card'
import { BrandMark } from './brand-mark'
import { bucketSize, fileCount } from './bucket-format'
import { BucketEstimate, useHostingPrices } from './hosting-prices'
import { bucketTarget, siteTarget } from './hosting-search'
import type { AppNode } from './map-model'
import { BuildPreview, type Build } from './project-build'
import { kinds, serviceNames, siteStatus, type ProjectMap } from './project-model'
import { ResourceMark } from './resource-cards'
import { ResourceLink } from './resource-link'
import { platePosition, STACK_COLUMNS, stackLayout, type StackPlate, type StackRow } from './stack-layout'
import { DatabasePair, type Start } from './start-options'
import './project-stacks.css'

export function MiniStacks({ model, project }: { model: ProjectMap; project: Project }) {
  const scope = JSON.stringify(useHostingKey())
  const state = { hostingProject: { slug: project.slug, id: project.id, scope } }
  const { apps, databases } = model.map
  const columns = Math.min(apps.length + model.sites.length, STACK_COLUMNS)
  const row = useMemo(() => stackLayout(apps, databases, columns || 1, model.sites).rows[0], [apps, databases, columns, model.sites])
  const head = databases[0] ?? model.sandboxes[0]
  const bucket = model.buckets[0]
  const storage = bucket && <Link {...bucketTarget(project.slug, bucket.id)}
    className={row || head ? 'mini-plate mini-bucket' : 'mini-head mini-bucket'} {...replayBlock} aria-label={'Open ' + bucket.name}>
    <ResourceMark kind="bucket" className={row || head ? 'size-3' : 'size-[22px]'} />
    <span className="max-w-full truncate">{bucket.name}</span>
    {model.buckets.length > 1 && <span>+{model.buckets.length - 1}</span>}
  </Link>
  if (!row) return (
    <div className="mini-stacks">
      {(head || !bucket) && <div className={head ? 'mini-head' : 'mini-empty'}>
        {head ? <ResourceMark kind={'kind' in head ? head.kind : 'sandbox'} className="size-[22px]" />
          : <SquareDashed size={22} aria-hidden />}
        <span className="max-w-full truncate">{head?.name || (model.missing.length ? 'Needs attention' : 'No services yet')}</span>
      </div>}
      {storage}
    </div>
  )
  return (
    <div className="mini-stacks">
      <div className="mini-grid" style={{ gridTemplateColumns: columns === 1 ? 'minmax(0, 58%)' : 'repeat(' + columns + ', minmax(0, 1fr))' }}>
        {row.apps.map((app, col) => (
          <Link key={app.id} to="/hosting/apps/$sandboxId" params={{ sandboxId: app.id }} state={state}
            {...replayBlock} aria-label={'Open ' + app.name} className="mini-app" data-docked={row.next[col] > 3}>
            <span aria-hidden><AppCover app={app} /></span>
          </Link>
        ))}
        {row.sites.map((item) => (
          <Link key={'site/' + item.id} {...siteTarget(project.slug, item.id)} {...replayBlock} aria-label={'Open ' + item.name}
            className="mini-app grid place-content-center justify-items-center gap-1 px-1" title={siteStatus(item.product)}>
            <Globe size={18} aria-hidden />
            <bdi className="max-w-full truncate text-[11px]">{item.name}</bdi>
          </Link>
        ))}
        {row.plates.map((cell, i) => {
          const style = platePosition(cell, row.next, true)
          if (cell.kind === 'spacer') return <div key={i} style={style} className="mini-plate" />
          const { database } = cell
          return (
            <Link key={i} style={style} to="/hosting/databases/$databaseId" params={{ databaseId: database.id }}
              state={state} className="mini-plate" {...replayBlock} aria-label={'Open ' + database.name}>
              {cell.kind === 'reference' ? <Chain size={10} aria-hidden /> : <DatabaseLogo kind={database.kind} className="size-[11px]" />}
              <span className="truncate">{database.name}</span>
            </Link>
          )
        })}
      </div>
      {storage}
    </div>
  )
}

function AddColumn({ name, database, start }: { name: string; database?: AppDatabase; start: Start }) {
  return (
    <section className="stack-add">
      <h2 className="flex min-w-0 items-center gap-2 px-1 pt-0.5 pb-2 font-medium">
        <Plus size={14} aria-hidden /><span className="truncate">Add to {name}</span>
      </h2>
      <button type="button" onClick={() => start({ kind: 'github', database: database?.id })}>
        <BrandMark name="github" size={16} />
        <span><span className="truncate">{database ? 'An app that uses ' + database.name : 'An app'}</span>
          <span className="start-meta">{database ? 'Connect with ' + databaseVariable(database.kind) : 'From a GitHub repository'}</span>
        </span><ChevronRight size={14} aria-hidden />
      </button>
      <button type="button" onClick={() => start({ kind: 'database' })}>
        <DatabasePair /><span>A database<span className="start-meta">It docks under the app you connect it to</span></span>
        <ChevronRight size={14} aria-hidden />
      </button>
      <button type="button" disabled><LayoutTemplate size={16} aria-hidden /><span>A template<span className="start-meta">Coming soon</span></span></button>
      <p className="start-meta px-1 pt-2">New apps get their own column.</p>
    </section>
  )
}

function Plate({ cell, row, mobile, added }: { cell: StackPlate; row: StackRow; mobile: boolean; added: boolean }) {
  const { database, users } = cell
  const shared = users.length > 1
  const also = shared && cell.width === 1
  const other = users.filter((app) => app !== row.apps[cell.col - 1])
  const names = serviceNames.format((also ? other : users).map((app) => app.name))
  const kind = kinds[database.kind]
  return (
    <div className="stack-plate" data-added={added} style={platePosition(cell, row.next)}>
      <ResourceLink resource={{ kind: 'database', id: database.id }} className="stack-store" column={row.apps[cell.col - 1].id}>
        {cell.kind === 'reference' ? <>
          <Chain size={14} aria-hidden /><span className="truncate">{database.name}</span>
          <span className="start-meta truncate">with {users[0].name}</span>
        </> : <>
          <DatabaseLogo kind={database.kind} className="size-5 shrink-0" />
          <span className="stack-name">{database.name}</span>
          {also && !mobile ? <span className="stack-also"><Chain size={12} aria-hidden />
            <span className="truncate">also used by {names}</span></span> :
            <span className="start-meta truncate">{shared ? (mobile ? 'shared with ' : 'Shared by ') + names : kind}</span>}
          {database.status !== 'ready' ? <span className="ml-auto text-xs">{databaseStatusText[database.status]}</span> :
            !also && !mobile && <code>{databaseVariable(database.kind)}</code>}
        </>}
      </ResourceLink>
    </div>
  )
}

function StackApp({ app, docked, build, column }: { app: AppNode; docked: boolean; build?: Build; column: number }) {
  const address = app.host || app.domain
  const progress = build && build.state !== 'live' ? build : undefined
  const status = progress?.state === 'failed' ? 'Build failed' : progress ? 'Building' : app.status
  const tone = status === 'Live' ? 'live' : app.attention || status === 'Build failed' ? 'error' : 'waiting'
  return (
    <>
      <div className="stack-address" style={{ gridColumn: column, gridRow: 1 }}>
        {address ? <Globe size={12} aria-hidden /> : <Lock size={12} aria-hidden />}
        <span className="truncate">{address || (app.worker ? 'Private, worker' : 'No address yet')}</span>
      </div>
      <article className="hosting-card stack-app" style={{ gridColumn: column, gridRow: 2 }} data-docked={docked} data-state={tone}>
        <ResourceLink resource={{ kind: 'app', id: app.id }} className="stack-link">
          <div className="hosting-cover">
            {progress ? <BuildPreview build={progress} /> : <AppCover app={app} />}
          </div>
          <div className="stack-caption">
            <AppMark app={app} className="size-[26px]" />
            <div className="grid min-w-0 flex-1">
              <span className="truncate font-medium text-brand-main-50">{app.name}</span>
              <span className="start-meta truncate">{progress ? progress.serving ? 'Previous release still serving'
                : progress.state === 'failed' ? 'Not live yet' : 'Goes live after the build' : app.worker ? 'Worker' : 'App'}</span>
            </div>
            <span className="stack-status"><i className="project-dot" data-tone={tone} />{status}</span>
          </div>
        </ResourceLink>
      </article>
    </>
  )
}

function StackSite({ item, project, column }: { item: SiteComponent; project: string; column: number }) {
  const { product } = item
  const status = siteStatus(product)
  const host = publicAddress(product?.url)?.host
  const tone = status === 'Published' ? 'live' : product ? 'waiting' : 'error'
  return <>
    <div className="stack-address" style={{ gridColumn: column, gridRow: 1 }}>
      {host ? <Globe size={12} aria-hidden /> : <Lock size={12} aria-hidden />}
      <span className="truncate">{host || 'No public address'}</span>
    </div>
    <article className="hosting-card stack-app" style={{ gridColumn: column, gridRow: 2 }} data-state={tone}>
      <ResourceLink resource={{ kind: 'project-site', project, id: item.id }} className="stack-link">
        <div className="hosting-cover grid place-content-center justify-items-center gap-2 px-3">
          <Globe aria-hidden size={32} strokeWidth={1.4} />
          <span className="start-meta max-[860px]:hidden">
            {product ? fileCount(product.file_count) + ' · ' + bucketSize(product.total_bytes) : 'Website missing'}
          </span>
        </div>
        <div className="stack-caption">
          <ResourceMark kind="site" className="size-[22px] shrink-0" />
          <div className="grid min-w-0 flex-1">
            <span className="truncate font-medium text-brand-main-50">{item.name}</span>
            <span className="start-meta truncate">Website{product?.current_version && ' · v' + product.current_version}</span>
          </div>
          <span className="stack-status"><i className="project-dot" data-tone={tone} />{status}</span>
        </div>
      </ResourceLink>
    </article>
  </>
}

function DatabaseHead({ database, col, compact }: { database: AppDatabase; col: number; compact?: boolean }) {
  const { id, name, kind, status } = database
  return (
    <>
      <div className="stack-address" style={{ gridColumn: col, gridRow: 1 }}><Lock size={12} aria-hidden />Private, no app yet</div>
      <div className="hosting-card stack-head" style={{ gridColumn: col, gridRow: 2 }}>
        <ResourceLink resource={{ kind: 'database', id }} className="stack-link">
          {!compact && <div className="hosting-cover">
            <DatabaseLogo kind={kind} className="size-[34px]" />{kinds[kind]}
            <span className="flex items-center gap-1.5"><Chain size={13} />Connect an app with <code>{databaseVariable(kind)}</code></span>
          </div>}
          <div className="stack-caption"><DatabaseLogo kind={kind} className="size-[26px]" />
            <span className="grid min-w-0 flex-1"><span className="truncate font-medium text-brand-main-50">{name}</span>
              <span className="start-meta">{compact ? kinds[kind] : 'No app uses it yet'}</span></span>
            <span className="stack-status"><i className="project-dot" data-tone={status === 'ready' ? 'live' : 'waiting'} />{databaseStatusText[status]}</span>
          </div>
        </ResourceLink>
      </div>
    </>
  )
}

function grid(columns: number, count: number, mobile: boolean): CSSProperties {
  if (mobile) return { gridTemplateColumns: 'minmax(0, 1fr)' }
  if (columns >= STACK_COLUMNS) return { gridTemplateColumns: `repeat(${STACK_COLUMNS}, minmax(0, 1fr))` }
  return { gridTemplateColumns: count > 1 ? 'repeat(2, minmax(0, 440px)) minmax(0, 340px)' :
    count === 1 ? 'minmax(0, 520px) minmax(0, 340px)' : 'minmax(0, 520px)' }
}

function BucketPlates({ buckets, project }: { buckets: BucketComponent[]; project: Project }) {
  const book = useHostingPrices()
  return buckets.map(({ id, name, usage, state }) => (
    <ResourceLink key={id} resource={{ kind: 'project-bucket', id, project: project.slug }}
      className="hosting-card stack-store stack-solo stack-bucket">
      <ResourceMark kind="bucket" className="size-5" />
      <span className="grid min-w-0 flex-1">
        <span className="flex min-w-0 items-baseline gap-2">
          <span className="stack-name">{name}</span>
          <span className="start-meta shrink-0">{state === 'closing' ? 'Closing' : 'File storage'}</span>
        </span>
        <span className="start-meta">{fileCount(usage.objects)} · {bucketSize(usage.bytes)}</span>
        <BucketEstimate book={book} bytes={usage.bytes} />
      </span>
      <ChevronRight size={14} aria-hidden />
    </ResourceLink>
  ))
}

function useReturnedCard(project: Project, mobile: boolean, { buckets, sites }: ProjectMap) {
  const map = useRef<HTMLElement>(null)
  const scope = JSON.stringify(useHostingKey())
  const target = useRouterState({ select: ({ location }) => location.state.hostingReturn })
  const [cleared, setCleared] = useState<typeof target>()
  // The current shell prefixes non-database services with "app/".
  const resource = target?.resource?.replace(/^app\/(?=bucket\/|site\/)/, '')
  const ready = buckets.some((item) => resource === 'bucket/' + item.id) || sites.some((item) => resource === 'site/' + item.id)
  useLayoutEffect(() => {
    if (!resource || cleared === target || !map.current || target?.project !== project.id || target.scope !== scope) return
    const matches = Array.from(map.current.querySelectorAll<HTMLElement>('[data-service]'))
      .filter((el) => el.dataset.service === resource)
    // Shared plates repeat on phones. Restore the exact row if it still exists.
    const card = matches.find((el) => el.dataset.column === target.column) ?? matches[0]
    if (!card) return
    card.dataset.returned = ''
    card.focus({ preventScroll: true })
    card.scrollIntoView?.({ block: 'nearest' })
    const clear = () => setCleared(target)
    document.addEventListener('click', clear, true)
    return () => {
      delete card.dataset.returned
      document.removeEventListener('click', clear, true)
    }
  }, [target, scope, project.id, cleared, mobile, resource, ready])
  return map
}

export function ProjectStacks({ model, project, truncated, start, emptyOpen, build }: {
  model: ProjectMap; project: Project; truncated: boolean; start?: Start; emptyOpen: boolean; build?: Build
}) {
  const { width } = useMediaQuery()
  const mobile = width !== undefined && width <= 860
  const map = useReturnedCard(project, mobile, model)
  const { map: { apps, databases }, sandboxes, buckets, sites } = model
  // Animate the first confirmed connection, never an optimistic placement.
  const [initialLinks] = useState(() => new Set(databases.filter((db) => db.linked_apps.length).map((db) => db.id)))
  const heads = !apps.length && !sites.length && !truncated ? databases.slice(0, mobile ? undefined : STACK_COLUMNS - 1) : []
  const count = apps.length + sites.length || heads.length
  const columns = mobile ? 1 : Math.min(STACK_COLUMNS, count + 1)
  const { rows, loose } = useMemo(() => stackLayout(apps, databases, columns, sites), [apps, databases, columns, sites])
  // With no apps, every database is loose and the first ones have their own cards.
  const standalone = loose.slice(heads.length)
  const showSlot = !mobile && count > 0 && count % columns === 0
  const firstReady = heads.find((db) => db.status === 'ready')
  const add = start && !mobile && !showSlot && !emptyOpen && <AddColumn name={project.name} database={firstReady} start={start} />
  const style = grid(columns, count, mobile)
  return (
    <section ref={map} aria-label="Hosting map" className="project-stacks" data-density={count >= 5 ? 'compact' : count >= 3 ? 'regular' : count === 2 ? 'pair' : 'single'}>
      {rows.map((row, r) => (
        <div className="stack-row" key={r} style={style}>
          {row.apps.map((app, col) => <StackApp key={app.id} app={app} column={col + 1} docked={row.next[col] > 3}
            build={build?.sandboxId === app.id ? build : undefined} />)}
          {row.sites.map((item, col) => <StackSite key={'site/' + item.id} item={item} project={project.slug}
            column={row.apps.length + col + 1} />)}
          {row.plates.map((cell, i) => cell.kind === 'spacer'
            ? <div key={i} className="stack-plate" style={platePosition(cell, row.next)} />
            : <Plate key={cell.database.id + '/' + cell.col} cell={cell} row={row} mobile={mobile}
              added={!initialLinks.has(cell.database.id)} />)}
          {r === rows.length - 1 && add}
        </div>
      ))}
      {mobile && heads.map((db) => (
        <div className="stack-row" style={style} key={db.id}>
          <DatabaseHead database={db} col={1} compact />
        </div>
      ))}
      {!mobile && !rows.length && (!!heads.length || add) && <div className="stack-row" style={style}>
        {heads.map((db, i) => <DatabaseHead database={db} key={db.id} col={i + 1} />)}
        {add}
      </div>}
      {(!!standalone.length || !!sandboxes.length || !!buckets.length || showSlot || (!mobile && !count)) && <div className="stack-shelf">
        <span className="start-meta">{truncated ? 'Other services' : 'On its own'}</span>
        <div className="grid min-w-0 gap-2">
          {!standalone.length && !sandboxes.length && !buckets.length && <span className="start-meta">Nothing yet</span>}
          {!!buckets.length && <BucketPlates buckets={buckets} project={project} />}
          {standalone.map((db) => (
            <article key={db.id} className="hosting-card stack-solo">
              <ResourceLink resource={{ kind: 'database', id: db.id }} className="stack-store">
                <DatabaseLogo kind={db.kind} className="size-5" /><span className="stack-name">{db.name}</span>
                <span className="start-meta truncate">{truncated ? 'Links not loaded' :
                  kinds[db.kind] + ', ' + (db.status === 'ready' ? 'unused' : databaseStatusText[db.status])}</span>
              </ResourceLink>
              {start && !truncated && db.status === 'ready' && <ResourceLink resource={{ kind: 'database', id: db.id, hash: 'connect' }}
                className="hosting-control">Connect<span className="sr-only"> {db.name}</span></ResourceLink>}
            </article>
          ))}
          {sandboxes.map((box) => (
            <ResourceLink key={box.id} resource={{ kind: 'sandbox', id: box.id }} className="hosting-card stack-store stack-solo">
              <ResourceMark kind="sandbox" mark={box.mark} className="size-5" />
              <span className="stack-name">{box.name}</span><span className="start-meta truncate">
                {['Sandbox', box.mark?.spec].filter(Boolean).join(', ')}</span>
            </ResourceLink>
          ))}
        </div>
        {start && showSlot && !emptyOpen && <button type="button" className="stack-slot" onClick={() => start({ kind: 'root' })}>
          <Plus size={14} aria-hidden /><span className="grid min-w-0">Add<span className="start-meta">
            New apps get their own column. A database docks under the app that uses it.
          </span></span>
        </button>}
      </div>}
      {mobile && start && !emptyOpen && <button type="button" className="stack-slot" onClick={() => start({ kind: 'root' })}>
        <Plus size={14} aria-hidden /><span className="grid min-w-0">
          <span className="truncate">Add to {project.name}</span>
          <span className="start-meta">{firstReady ? 'Add an app and connect it in one step'
            : apps.length ? 'A database docks under the app that uses it' : 'Add an app or a database'}</span>
        </span>
      </button>}
    </section>
  )
}
