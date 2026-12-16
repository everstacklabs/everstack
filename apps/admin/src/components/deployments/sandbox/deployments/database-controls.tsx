import { Database, Layers3 } from 'lucide-react'
import { useHostingRedesign } from '@/lib/hosting-redesign'
import { useId, useState } from 'react'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import postgres from '@/assets/logos/postgres.svg'
import redis from '@/assets/logos/redis.svg'
import { cn } from '@/lib/utils'
import type { AppDatabase, DatabaseCatalog, DatabaseKind } from '@/server/app-services'
import { SETTINGS_LINK } from '../settings-rows'
import { Field, FIELD, META } from './page-parts'
import { useDatabaseChange } from './use-databases'

const { Input } = ui
const engines = {
  postgres: { name: 'Postgres', icon: Database, logo: postgres, variable: 'DATABASE_URL' },
  redis: { name: 'Redis', icon: Layers3, logo: redis, variable: 'REDIS_URL' },
} as const
export const databaseVariable = (kind: DatabaseKind) => engines[kind].variable

export function databaseCapacityNote(catalog: DatabaseCatalog) {
  if (catalog.services.length >= catalog.limit) return 'All database slots are in use. Databases awaiting deletion count toward this limit.'
  if (catalog.pool_status === 'full') return 'This region has no free database slots. Try again later.'
  if (catalog.pool_status === 'unavailable') return 'We couldn’t check database capacity in this region. Try again shortly.'
  return ''
}

export function DatabaseLogo({ kind, className }: { kind: DatabaseKind; className: string }) {
  return <img alt="" src={engines[kind].logo} className={className} />
}

export function Engine({ kind }: { kind: DatabaseKind }) {
  const { name, icon: Icon } = engines[kind]
  const redesign = useHostingRedesign()
  return (
    <span className="inline-flex items-center gap-1.5">
      {redesign ? <DatabaseLogo kind={kind} className="size-4" /> : <Icon aria-hidden className="size-3.5" />}{name}
    </span>
  )
}

export const databaseStatusText: Record<AppDatabase['status'], string> = {
  provisioning: 'Provisioning',
  ready: 'Ready',
  suspending: 'Pausing',
  suspended: 'Paused',
  retiring: 'Stopping',
  retained: 'Awaiting deletion',
  purging: 'Deleting',
  error: 'Retrying',
  storage_error: 'Storage needs recovery',
}

export function DatabaseStatus({ status }: { status: AppDatabase['status'] }) {
  return (
    <span className={cn('inline-flex items-center gap-1.5 text-xs', status === 'error' || status === 'storage_error' ? 'text-danger' : 'text-brand-main-300')}>
      <span aria-hidden className={cn('size-1.5 rounded-full', status === 'ready' ? 'bg-emerald-500' : 'bg-current')} />
      {databaseStatusText[status]}
    </span>
  )
}

export function DatabaseCreator({ catalog, onClose, onLink, existing }: {
  catalog: DatabaseCatalog
  onClose: () => void
  onLink?: (database: AppDatabase) => void
  existing?: string[]
}) {
  const [kind, setKind] = useState<DatabaseKind>('postgres')
  const [name, setName] = useState('')
  const group = useId()
  const change = useDatabaseChange()
  const variable = databaseVariable(kind)
  const replaces = existing?.includes(variable)
  const problem = !catalog.can_provision
    ? 'Only an admin can create databases.'
    : databaseCapacityNote(catalog) || (!/^[a-z][a-z0-9-]{0,46}[a-z0-9]$/.test(name)
        ? 'Use 2–48 lowercase letters, digits or hyphens. Start with a letter and end with a letter or digit.'
        : catalog.services.some((db) => db.name === name)
          ? 'This name is already in use.'
          : '')
  const create = () => {
    if (problem || change.isPending) return
    change.mutate({ action: 'create', kind, name }, {
      onSuccess: (database) => {
        if (onLink && database) onLink(database)
        else onClose()
      },
    })
  }
  return (
    <fieldset
      aria-label="New database"
      disabled={change.isPending}
      className="min-w-0 space-y-3 py-3"
      onKeyDown={(event) => {
        if (event.key === 'Escape' && !change.isPending) onClose()
        if (event.key === 'Enter' && event.target instanceof HTMLInputElement) {
          event.preventDefault()
          if (event.target.type === 'text' && !event.nativeEvent.isComposing) create()
        }
      }}
    >
      <div className="grid gap-2 sm:grid-cols-2">
        {(['postgres', 'redis'] as const).map((engine) => (
          <label key={engine} className={cn(
            'flex cursor-pointer items-start gap-2.5 rounded-md border p-3 text-[13px] focus-within:ring-1 focus-within:ring-brand-main-300',
            engine === kind ? 'border-brand-main-400 text-brand-main-50' : 'border-[var(--es-edge)] text-brand-main-300',
          )}>
            <input type="radio" name={group} value={engine} aria-label={engines[engine].name} checked={kind === engine}
              onChange={() => { setKind(engine); change.reset() }} className="mt-0.5 size-3.5" />
            <span className="flex min-w-0 flex-col gap-1">
              <Engine kind={engine} />
              <code className={cn('text-xs', META)}>{databaseVariable(engine)}</code>
            </span>
          </label>
        ))}
      </div>
      <Field label="Database name">
        <Input autoFocus type="text" autoComplete="off" autoCapitalize="none" spellCheck={false}
          value={name} onChange={(e) => { setName(e.target.value); change.reset() }}
          placeholder={kind === 'postgres' ? 'orders' : 'sessions'} className={cn(FIELD, 'font-mono')} />
      </Field>
      {problem && name && <p className="text-xs text-danger" role="alert">{problem}</p>}
      <p className={cn('text-xs leading-5', META)}>
        Creates a private database now with its own {catalog.storage_gib} GiB volume. It stays available when apps stop or are deleted.
        {onLink && <> Canceling deployment or undoing the link keeps the database.</>}
      </p>
      {replaces && <p className="text-xs text-brand-main-200">This will stage a replacement for <code>{variable}</code>.</p>}
      {change.error && <p className="text-xs text-danger" role="alert">{change.error.message}</p>}
      <div className="flex flex-wrap items-center gap-3">
        <Button type="button" className="h-7 text-xs" onClick={create} disabled={!!problem || change.isPending}>
          {change.isPending ? 'Creating…' : onLink ? (replaces ? 'Create and replace link' : 'Create and link') : 'Create database'}
        </Button>
        <button type="button" className={SETTINGS_LINK} onClick={onClose}>Cancel</button>
      </div>
    </fieldset>
  )
}
