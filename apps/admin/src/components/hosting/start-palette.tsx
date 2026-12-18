import { Fragment, useContext, useLayoutEffect, useRef, useState, type KeyboardEvent } from 'react'
import * as Dialog from '@radix-ui/react-dialog'
import { useNavigate } from '@tanstack/react-router'
import { ArrowLeft, ArrowUpRight, FolderOpen, Globe, Search, Sparkles } from 'lucide-react'
import { DatabaseLogo } from '@/components/deployments/sandbox/deployments/database-controls'
import { NavigationOpener } from '@/components/layout/shell/bar-menu'
import { useHostingInfo, useHostingKey } from '@/components/layout/shell/hosting-scope'
import { hostingCommands } from '@/components/layout/shell/hosting-targets'
import { replayBlock } from '@/lib/replay-privacy'
import { productAccess, type ProjectCapabilities } from '@/server/hosting-policy'
import type { Environment } from '@/server/hosting-projects'
import { HostingEstimate, legacyDatabaseItem, useHostingPrices } from './hosting-prices'
import { PlaceResources } from './place-resources'
import type { FormOrigin } from './project-forms'
import { kinds, projectMap, serviceNames, siteStatus } from './project-model'
import { StartChoice } from './start-choice'
import { BucketChoicePrice } from './start-bucket'
import { bucketTarget, siteTarget } from './hosting-search'
import { StartConfig, useStartDatabases } from './start-config'
import { DirectoryChoices } from './start-directory'
import { ExistingChoices, PlaceChoice } from './start-existing'
import { GitHubChoices } from './start-github'
import { engines, pastedStart, startChoices, startContext, startPageView, type Start, type StartPage } from './start-registry'
import './start-palette.css'

function DatabaseChoices({ term, next, inside }: { term: string; next: Start; inside: boolean }) {
  const book = useHostingPrices()
  const catalog = useStartDatabases(!!book)
  const matches = engines.filter((engine) => engine.includes(term))
  return (
    <>
      {matches.map((engine) => <StartChoice key={engine} icon={<DatabaseLogo kind={engine} className="size-5" />}
        title={kinds[engine]} detail={engine === 'postgres' ? 'Relational database' : 'For caches, queues and sessions'}
        hint={book && catalog.isSuccess && catalog.data?.can_provision ? <HostingEstimate book={book} variant="choice"
          items={[legacyDatabaseItem('database', engine, catalog.data.storage_gib)]} /> : undefined}
        select={() => next({ kind: 'provision', engine })} />)}
      <p className="start-note">{!matches.length ? 'No matching databases.' : inside
        ? 'You can connect it to apps in this project.' : 'Start with a private database and connect an app later.'}</p>
    </>
  )
}

function RootChoices({ query, environment, caps, next, close }: {
  query: string; environment?: Environment; caps: ProjectCapabilities; next: Start; close: () => void
}) {
  const info = useHostingInfo()
  const user = useHostingKey()[2]
  const inside = !!environment
  const navigate = useNavigate()
  const context = startContext(inside, caps)
  const term = query.trim().toLowerCase()
  const pasted = pastedStart(query, context)
  if (pasted) {
    const { title, detail, icon, page, disabled, heading } = pasted
    return (
      <>
        {heading && <div className="start-note">{heading}</div>}
        <StartChoice icon={icon} title={title} detail={detail} hint={heading ? <kbd>↵</kbd> : undefined}
          disabled={disabled} select={page && (() => next(page))} />
      </>
    )
  }
  const model = term && environment ? projectMap(environment) : undefined
  const map = model?.map
  const access = productAccess(caps)
  const sites = access.sites ? model?.sites.filter((item) =>
    [item.name, item.slug, item.product?.slug, 'Website'].some((word) => word?.toLowerCase().includes(term))).slice(0, 10) ?? [] : []
  const buckets = access.buckets ? model?.buckets.filter((item) =>
    [item.name, item.slug, 'File storage', 'Bucket'].some((word) => word.toLowerCase().includes(term))).slice(0, 10) ?? [] : []
  const hits = term && info && !!info.project === inside ? hostingCommands(info).flatMap((row) => {
    const { target } = row
    const store = target.to === '/hosting/databases/$databaseId'
      ? map?.databases.find(({ id }) => id === target.params.databaseId) : undefined
    const users = store && map?.apps.filter((app) => store.linked_apps.includes(app.id)).map((app) => app.name)
    const detail = store ? kinds[store.kind] + (users?.length ? ', used by ' + serviceNames.format(users) : '') : row.label
    return [...row.keywords, detail].some((word) => word.toLowerCase().includes(term))
      ? [{ ...row, detail, engine: store?.kind }] : []
  }).slice(0, 10) : []
  const choices = startChoices(context, term)
  return (
    <>
      {!!(hits.length || buckets.length || sites.length) && <p className="start-note">{inside ? 'In this project' : 'Projects'}</p>}
      {environment && sites.map((item) => <StartChoice key={item.id} title={item.name} detail={'Website · ' + siteStatus(item.product)}
        icon={<Globe size={16} />} hint={<span className="start-meta">Go to</span>}
        select={() => { close(); void navigate(siteTarget(environment.project.slug, item.id)) }} />)}
      {environment && buckets.map((item) => <StartChoice key={item.id} title={item.name} detail="File storage"
        icon={<FolderOpen size={16} />} hint={<span className="start-meta">Go to</span>}
        select={() => { close(); void navigate(bucketTarget(environment.project.slug, item.id)) }} />)}
      {hits.map((row, index) => <StartChoice key={index} title={row.name} detail={row.detail}
        icon={row.engine ? <DatabaseLogo kind={row.engine} className="size-5" /> : <ArrowUpRight size={16} />}
        hint={<span className="start-meta">Go to</span>} select={() => { close(); void navigate(row.target) }} />)}
      {!!term && !!choices.length && <p className="start-note">Add</p>}
      {choices.map(({ id, group, title, detail, icon, page, disabled }, index) => (
        <Fragment key={id + '/' + title}>
          {!term && group === 'more' && choices[index - 1]?.group !== group && <p className="start-note">More</p>}
          <StartChoice title={title} detail={detail} icon={icon} select={page && (() => next(page))}
            hint={page?.kind === 'bucket' && user && caps.feature?.('show_prices') ? <BucketChoicePrice /> : undefined}
            disabled={disabled} />
        </Fragment>
      ))}
      {!!term && (choices.length || hits.length || buckets.length || sites.length ? (
        <button type="button" className="start-quiet mt-2" onClick={() => next({ kind: 'directory' })}>
          <Search size={15} aria-hidden /> Search across Hosting
        </button>
      ) : <>
        <StartChoice title="Search across Hosting" detail="Find projects and services in this instance" icon={<Search size={16} />}
          select={() => next({ kind: 'directory' })} />
        <StartChoice title="Set it up for me" detail="Describe what you need to an agent" icon={<Sparkles size={16} />} />
      </>)}
    </>
  )
}

const titles: Partial<Record<StartPage['kind'], string>> = {
  directory: 'Search across Hosting',
  bucket: 'New file storage',
  root: 'Describe what you want to run, or paste a repo or image link', github: 'Search repositories',
  existing: 'Search what exists', database: 'Choose a database', empty: 'Empty project', group: 'Start from a repository',
  place: 'Add an existing one', configure: 'Deploy a GitHub repository', sandbox: 'New sandbox', provision: 'New database',
}

type Props = FormOrigin & { caps: ProjectCapabilities; environment?: Environment; page?: StartPage }

export function StartPalette({ caps, environment, page: initial, trigger, onClose }: Props) {
  const [history, setHistory] = useState<StartPage[]>(() => initial && initial.kind !== 'root'
    ? [{ kind: 'root' }, initial] : [initial ?? { kind: 'root' }])
  const page = history[history.length - 1]
  const [busy, setBusy] = useState(false)
  const [query, setQuery] = useState(initial?.kind === 'root' ? initial.query || '' : '')
  const search = useRef<HTMLInputElement>(null)
  const panel = useRef<HTMLDivElement>(null)
  const previous = useRef(document.activeElement)
  const opener = useContext(NavigationOpener)
  const inside = !!environment
  const products = productAccess(caps)
  const initialMode = useRef(products.mode)
  const choosingSite = page.kind === 'site' || (page.kind === 'existing' && page.sitesOnly)
  const lost = choosingSite && (!products.canPlaceSites || products.mode !== initialMode.current)
  useLayoutEffect(() => { if (lost) onClose() }, [lost, onClose])
  const moving = (page.kind === 'place' || page.kind === 'existing' || page.kind === 'site') && page.move
  const title = page.kind === 'directory' ? titles.directory : environment ? 'Add to ' + environment.project.name :
    moving ? 'Move to project' : 'New project'
  const config = page.kind === 'configure' || page.kind === 'provision' || page.kind === 'sandbox'
  const wide = config || page.kind === 'bucket' || page.kind === 'site'
  const picker = ['root', 'directory', 'github', 'existing', 'database'].includes(page.kind)
  const allowed = page.kind === 'root' || page.kind === 'directory' ||
    ((page.kind === 'empty' || page.kind === 'group') && !inside ? caps.write : caps.place)
  const heading = page.kind === 'configure' ? 'Deploy ' + page.repo.fullName :
    page.kind === 'existing' && page.sitesOnly ? 'Choose an existing website' :
    page.kind === 'site' ? moving ? 'Move website' : 'Add website' :
    page.kind === 'provision' ? 'New ' + kinds[page.engine] :
    page.kind === 'place' && !inside ? (moving ? 'Move ' : 'Start with ') + page.resource.name : titles[page.kind] ?? title
  const next: Start = (value) => {
    setHistory([...history, value])
    if (value.kind !== 'directory') setQuery('')
  }
  const view = startPageView(page, next, startContext(inside, caps), { environment, onBusy: setBusy, onClose })
  const back = () => {
    if (!busy && history.length > 1) {
      setHistory(history.slice(0, -1))
      if (page.kind !== 'directory') setQuery('')
    }
  }
  const close = () => { if (!busy) onClose() }
  const term = query.trim().toLowerCase()
  const container = document.querySelector<HTMLElement>('[data-hosting-content]')
  useLayoutEffect(() => {
    const target = search.current ?? panel.current?.querySelector<HTMLInputElement>('input:not(:disabled)')
    target?.focus()
  }, [page])
  useLayoutEffect(() => {
    const node = panel.current
    if (!node || !picker) return
    // The list can change after an asynchronous repository or inventory read.
    const reset = () => {
      const current = node.querySelector<HTMLElement>('.start-choice[data-active]')
      if (current?.matches(':enabled')) return
      current?.removeAttribute('data-active')
      node.querySelector('.start-choice:enabled')?.setAttribute('data-active', '')
    }
    node.querySelector('.start-choice[data-active]')?.removeAttribute('data-active')
    reset()
    const observer = new MutationObserver(reset)
    observer.observe(node, { childList: true, subtree: true, attributeFilter: ['disabled'] })
    return () => observer.disconnect()
  }, [page, term, picker])
  const highlight = (choice: Element, scroll = false) => {
    panel.current?.querySelector('.start-choice[data-active]')?.removeAttribute('data-active')
    choice.setAttribute('data-active', '')
    if (scroll) choice.scrollIntoView?.({ block: 'nearest' })
  }
  const keyboard = (event: KeyboardEvent) => {
    if (event.nativeEvent.isComposing) return
    if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
      event.preventDefault()
      close()
      return
    }
    if (event.target !== search.current || !panel.current) return
    const choices = [...panel.current.querySelectorAll<HTMLButtonElement>('.start-choice:enabled')]
    const i = choices.findIndex((item) => item.hasAttribute('data-active'))
    if (['ArrowUp', 'ArrowDown'].includes(event.key) && choices.length) {
      event.preventDefault()
      highlight(choices[(i + (event.key === 'ArrowUp' ? -1 : 1) + choices.length) % choices.length], true)
    } else if (event.key === 'Enter') {
      event.preventDefault()
      choices[i]?.click()
    } else if (event.key === 'Backspace' && !query && page.kind !== 'root') {
      event.preventDefault()
      back()
    }
  }
  return (
    <Dialog.Root open onOpenChange={(open) => { if (!open) close() }}>
      <Dialog.Portal container={container}>
        <Dialog.Overlay className="start-overlay" data-empty={inside && !environment.components.length} data-portal={!!container}>
          <Dialog.Content ref={panel} className="start-panel" data-hosting-start="" data-wide={wide}
            aria-describedby={undefined} {...replayBlock} onKeyDown={keyboard}
            onOpenAutoFocus={(event) => { if (search.current) { event.preventDefault(); search.current.focus() } }}
            onCloseAutoFocus={(event) => {
              // Wait for the dialog to release focus. A dismissed phone drawer
              // leaves the body active and its original trigger disconnected.
              const origin = trigger?.current ?? previous.current
              const target = origin instanceof HTMLElement && origin !== document.body && origin.isConnected
                ? origin : opener?.current
              if (!target) return
              event.preventDefault()
              target.focus()
            }}>
            <Dialog.Title className="sr-only">{title}</Dialog.Title>
            <div className="start-bar">
              {page.kind === 'root' ? <Sparkles size={16} aria-hidden /> :
                <button type="button" className="start-quiet" disabled={busy} aria-label="Back" onClick={back}><ArrowLeft size={16} /></button>}
              {picker ? <input ref={search} placeholder={heading} {...replayBlock} aria-label={heading} autoComplete="off" spellCheck={false}
                value={query} onChange={(event) => setQuery(event.target.value)} /> :
                <><h2 className="min-w-0 flex-1 truncate text-[15px] font-medium text-brand-main-50">{heading}</h2>
                  <span className="start-meta max-[860px]:hidden">{title}</span></>}
              <button type="button" className="start-quiet hosting-keys" aria-label="Close" disabled={busy} onClick={close}>
                <kbd>esc</kbd>
              </button>
            </div>
            {!allowed || lost || view === null ? <p className="start-note" role="alert">Your access changed. Ask an owner or admin to continue.</p> :
              view ?? (picker ? <>
                <div className="start-body" key={page.kind} onMouseMove={(event) => {
                  const target = event.target instanceof Element && event.target.closest('.start-choice:enabled')
                  if (target) highlight(target)
                }}>
                  {page.kind === 'root' && <RootChoices query={query} environment={environment} caps={caps} next={next} close={close} />}
                  {page.kind === 'directory' && <DirectoryChoices term={term} close={close} access={products} />}
                  {page.kind === 'database' && <DatabaseChoices term={term} inside={inside} next={next} />}
                  {page.kind === 'github' && <GitHubChoices query={query} database={page.database} next={next} focus={() => search.current?.focus()} />}
                  {page.kind === 'existing' && <ExistingChoices term={term} inside={inside} copies={page.copies} move={page.move}
                    products={products} sitesOnly={page.sitesOnly} next={next} />}
                </div>
                <footer className="start-foot hosting-keys">
                  <span><kbd>↑</kbd><kbd>↓</kbd> move</span><span><kbd>↵</kbd> choose</span>
                  {page.kind !== 'root' && <span><kbd>⌫</kbd> back</span>}
                  <span className="ml-auto max-[860px]:hidden">{title}</span>
                </footer>
              </> : config ? <StartConfig page={page} environment={environment} onBusy={setBusy} onClose={onClose} />
                : page.kind === 'place' ? <PlaceChoice resource={page.resource} move={page.move} environment={environment}
                  busy={busy} onBusy={setBusy} onClose={onClose} />
                : page.kind === 'empty' || page.kind === 'group' ? <PlaceResources canPlace={caps.place} repository={page.kind === 'group' ? page.repository : undefined}
                  embedded={{ empty: page.kind === 'empty', onBusy: setBusy }} onClose={onClose} /> : null)}
          </Dialog.Content>
        </Dialog.Overlay>
      </Dialog.Portal>
    </Dialog.Root>
  )
}

export function useStartPalette(caps: ProjectCapabilities, environment?: Environment) {
  const [page, open] = useState<StartPage | undefined>(() =>
    caps.place && environment && !environment.truncated && !environment.components.length ? { kind: 'root' } : undefined)
  return {
    open, toggle: () => open((current) => current ? undefined : { kind: 'root' }),
    dialog: page && <StartPalette caps={caps} environment={environment} page={page} onClose={() => open(undefined)} />,
  }
}
