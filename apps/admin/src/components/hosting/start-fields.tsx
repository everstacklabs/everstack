import { replayBlock } from '@/lib/replay-privacy'
import { useId, useState } from 'react'
import { Check, ChevronDown, Lock } from 'lucide-react'
import ubuntu from '@/assets/logos/ubuntu.svg'
import { databaseStatusText, databaseVariable, DatabaseLogo } from '@/components/deployments/sandbox/deployments/database-controls'
import { specWords } from '@/components/deployments/sandbox/sandbox-model'
import type { DatabaseKind } from '@/server/app-services'
import type { SandboxMachineSizeOption } from '@/server/sandbox'
import { AppMark } from './app-card'
import { BrandMark } from './brand-mark'
import { FrameworkLogo, frameworkFor } from './framework-logo'
import { HostingEstimate, machineItem, type HostingPriceBook } from './hosting-prices'
import { kinds, type ProjectMap } from './project-model'
import { useBranches } from './start-github'
import type { Repository } from './start-options'

export function ComingSoon({ name }: { name: string }) {
  return <button type="button" className="start-disabled" disabled>{name}<span className="start-meta">Coming soon</span></button>
}

export function SourceFields({ repo, branch, setBranch, build, setBuild, start, setStart, port, setPort }: {
  repo: Repository; branch: string; setBranch: (value: string) => void; build: string; setBuild: (value: string) => void
  start: string; setStart: (value: string) => void; port: string; setPort: (value: string) => void
}) {
  const branches = useBranches(repo)
  const list = useId()
  const hint = useId()
  return (
    <>
      <section className="start-section">
        <h3>Source</h3>
        <div className="start-source">
          <BrandMark name="github" size={20} />
          <span className="grid min-w-0 flex-1">
            <span className="truncate text-brand-main-50">{repo.fullName}</span>
            <span className="start-meta truncate">
              {[repo.installationId ? repo.private ? 'Private' : 'Public' : 'Public checkout', repo.language].filter(Boolean).join(' · ')}
            </span>
          </span>
          <input className="project-field" aria-label="Branch" placeholder="Branch, tag or SHA" value={branch}
            autoComplete="off" list={list} onChange={(event) => setBranch(event.target.value)} />
          <datalist id={list}>{branches.data?.map(({ name }) => <option key={name} value={name} />)}</datalist>
        </div>
        {branches.isError && <p className="start-meta mt-1">Couldn’t load branches. Type a branch, tag or commit.</p>}
        <div className="mt-2 flex flex-wrap items-start gap-x-5 gap-y-1">
          <div>
            <div className="start-toggle"><input type="checkbox" disabled aria-label="Automatic redeploy" aria-describedby={hint} />
              <ComingSoon name="Deploy again on every push" />
            </div>
            <p id={hint} className="start-meta pl-6">Turn on after the first deploy</p>
          </div>
          <ComingSoon name="Detect framework" />
        </div>
      </section>
      <section className="start-section">
        <h3>Build and start</h3>
        <div className="start-grid">
          <label><span>Build command</span>
            <input className="project-field font-mono text-xs" value={build} onChange={(event) => setBuild(event.target.value)}
              autoComplete="off" placeholder="Optional" />
          </label>
          <label><span>Start command</span>
            <input className="project-field font-mono text-xs" value={start} onChange={(event) => setStart(event.target.value)}
              autoComplete="off" placeholder="Required" required />
          </label>
          <label><span>Root folder</span><input className="project-field font-mono text-xs" disabled value="Coming soon" /></label>
          <label><span>Port</span>
            <input inputMode="numeric" className="project-field font-mono text-xs" value={port} required
              onChange={(event) => setPort(event.target.value)} />
          </label>
        </div>
        <p className="start-meta mt-1.5">Commands run from the repository root. Listen on the injected PORT.</p>
      </section>
    </>
  )
}

export function DatabaseFields({ engine, map, selected, onSelect, allowed }: {
  engine: DatabaseKind; map?: ProjectMap; selected: Set<string>; onSelect: (ids: Set<string>) => void; allowed: boolean
}) {
  const apps = map?.map.apps ?? []
  const variable = databaseVariable(engine)
  return (
    <>
      <section className="start-section">
        <h3><DatabaseLogo kind={engine} className="size-[18px]" />{kinds[engine]}</h3>
        <div className="start-grid">
          <label><span>Version</span><select disabled className="project-field"><option>Coming soon</option></select></label>
          <label><span>Backups</span><select disabled className="project-field"><option>Coming soon</option></select></label>
        </div>
        <div className="mt-3 flex flex-wrap gap-4"><ComingSoon name="Database size" /><ComingSoon name="Public access" /></div>
      </section>
      <section className="start-section">
        <h3>Connect to apps{apps.length ? ' in this project' : ''}</h3>
        {!apps.length && <p className="start-meta">This project has no apps yet. You can connect one later.</p>}
        {apps.map((app) => {
          const busy = !app.releaseId || app.status !== 'Live'
          const taken = app.databases.find((db) => db.kind === engine)
          return (
            <label className="start-toggle py-1" key={app.id}>
              <input type="checkbox" {...replayBlock} aria-label={'Connect ' + app.name} checked={selected.has(app.id)}
                disabled={!allowed || !!taken || busy} onChange={(event) => {
                  const ids = new Set(selected)
                  if (event.target.checked) ids.add(app.id)
                  else ids.delete(app.id)
                  onSelect(ids)
                }} />
              <AppMark app={app} className="size-[18px]" />
              <span className="grid min-w-0">
                <span className="truncate">{app.name}</span>
                <span className="start-meta">{taken ? variable + ' is already used by ' + taken.name :
                  busy ? 'Requires a live deployment' : !allowed ? 'Connection unavailable' :
                    selected.has(app.id) ? 'Gets ' + variable : 'Not connected'}</span>
              </span>
            </label>
          )
        })}
        {!!apps.length && <p className="start-meta mt-2">Selected apps redeploy to pick up {variable}. Existing variables are preserved.</p>}
      </section>
    </>
  )
}

export function Variables({ value, onChange, map, selection, select, canAdd, canLink }: {
  value: string; onChange: (text: string) => void; map?: ProjectMap; selection: string; select: (id: string) => void
  canAdd: boolean; canLink: boolean
}) {
  const stores = map?.map.databases ?? []
  return (
    <section className="start-section">
      <h3 className="flex-wrap">Variables<span className="start-meta">Paste .env values</span>
        <span className="ml-auto"><ComingSoon name="Read .env.example" /></span>
      </h3>
      <textarea className="project-field font-mono text-xs" rows={2} value={value} spellCheck={false}
        autoComplete="off" aria-label="Variables" onChange={(event) => onChange(event.target.value)} placeholder="NAME=value" />
      <p className="start-meta mt-1">Saved as secrets and available at start time.</p>
      {!!stores.length && <label className="start-label mt-2">
        <span>Use a database in this project</span>
        <select className="project-field" value={selection === 'new' ? '' : selection}
          disabled={!canLink} onChange={(event) => select(event.target.value)}>
          <option value="">None</option>
          {stores.map((row) => <option key={row.id} value={row.id} disabled={row.status !== 'ready'}>
            {row.name} · {row.status === 'ready' ? databaseVariable(row.kind) : databaseStatusText[row.status]}
          </option>)}
        </select>
      </label>}
      <label className="start-toggle mt-1.5">
        <input type="checkbox" aria-label="Add Postgres" checked={selection === 'new'} disabled={!canAdd && selection !== 'new'}
          onChange={(event) => select(event.target.checked ? 'new' : '')} />
        <DatabaseLogo kind="postgres" className="size-4" />
        <span>Add Postgres for <code>DATABASE_URL</code></span>
      </label>
    </section>
  )
}

export function NameFields({ name, onName, inside, app }: {
  name: string; onName: (name: string) => void; inside: boolean; app: boolean
}) {
  return (
    <section className="start-section">
      <h3>Name and address</h3>
      <div className="start-grid">
        <label><span>{inside ? 'Service name' : 'Project name'}</span>
          <input className="project-field" required autoComplete="off" value={name} onChange={(event) => onName(event.target.value)} />
        </label>
        <div className="start-label"><span>Address</span>
          {app ? <ComingSoon name="Custom address" /> : <span className="start-meta inline-flex items-center gap-1"><Lock size={13} />Private</span>}
        </div>
        <div className="start-label"><span>Environment</span>
          <div className="flex flex-wrap items-center gap-2">
            <span className="start-quiet start-selected"><Check aria-hidden size={12} />Production</span>
            <ComingSoon name="Preview" />
          </div>
        </div>
      </div>
    </section>
  )
}

export function MachineLine({ name, template, sizes, size, choose, book, machineClass, hasTotal }: {
  book: HostingPriceBook | null; machineClass?: string; hasTotal: boolean
  name: string; template?: { name: string; slug: string }; sizes: SandboxMachineSizeOption[]
  size?: SandboxMachineSizeOption; choose: (id: string) => void
}) {
  const [open, setOpen] = useState(false)
  const framework = frameworkFor(template?.slug)
  return (
    <>
      <div className="start-summary-line">
        {framework ? <FrameworkLogo framework={framework} className="size-5 shrink-0" /> :
          template?.slug === 'ubuntu' ? <img src={ubuntu} alt="" width={20} height={20} /> : <BrandMark name="github" size={20} />}
        <span className="flex-1"><span className="truncate">{name || 'Sandbox'}</span>
          <span className="start-meta">{size ? specWords(size, true) : template?.name || 'Gateway defaults'}</span></span>
        {size && <button type="button" aria-expanded={open} className="start-quiet" onClick={() => setOpen(!open)}>
          Size<ChevronDown size={12} aria-hidden />
        </button>}
      </div>
      {book && <div className="mt-2" aria-live="polite">
        <HostingEstimate book={book} items={[machineItem('machine', machineClass, size)]}
          variant={hasTotal ? 'compact' : 'detail'} />
      </div>}
      {open && <div className="mt-2 grid gap-1" role="radiogroup" aria-label="Machine size">
        {sizes.map((option) => <label className="start-size" key={option.id}>
          <input type="radio" name="machine-size" checked={option.id === size?.id} onChange={() => choose(option.id)} />
          <span className="grid min-w-0">{option.id}<span className="start-meta">{specWords(option, true)}</span>
            <HostingEstimate book={book} items={[machineItem('machine', machineClass, option)]} variant="compact" />
          </span>
        </label>)}
      </div>}
    </>
  )
}
