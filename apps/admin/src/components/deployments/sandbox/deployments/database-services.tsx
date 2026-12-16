import { useHostingRedesign } from '@/lib/hosting-redesign'
import { Link, useLocation } from '@tanstack/react-router'
import { Plus, RotateCcw } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { ListError } from '@/components/layout/shell/list-error'
import { cn } from '@/lib/utils'
import type { AppDatabase, DatabaseCatalog } from '@/server/app-services'
import { friendlyTime, SETTINGS_LINK, SettingsCard, SettingsNote, SettingsRow } from '../settings-rows'
import { DatabaseCreator, DatabaseStatus, databaseCapacityNote, databaseVariable, Engine } from './database-controls'
import { Field, FIELD, Frame, META } from './page-parts'
import { useDatabaseChange, useDatabases } from './use-databases'

const { Input } = ui
const BUTTON = 'h-7 gap-1.5 px-2 text-xs'

export function DatabaseItem({ database, catalog, selected, renderLink, renderActions, onChanged }: {
  database: AppDatabase
  catalog: DatabaseCatalog
  selected?: boolean
  renderLink?: (id: string) => React.ReactNode
  renderActions?: (actions: React.ReactNode) => React.ReactNode
  onChanged?: () => void
}) {
  const [confirm, setConfirm] = useState<string>()
  const change = useDatabaseChange()
  const { id, name, kind, linked_apps: linked, status, purge_after: purge } = database
  const row = useRef<HTMLDivElement>(null)
  // The catalog arrives after the router's initial fragment scroll.
  useEffect(() => {
    if (selected) row.current?.scrollIntoView({ block: 'center' })
  }, [selected])
  const canRestore = purge && status !== 'purging' && Date.parse(purge) > Date.now() && catalog.can_provision
  const canDelete = !purge && !linked.length && catalog.can_delete
  const actions = (
    <>
      {canRestore && (
        <Button type="button" variant="outline" className={BUTTON} disabled={change.isPending}
          onClick={() => change.mutate({ action: 'restore', id }, { onSuccess: () => onChanged?.() })}>
          <RotateCcw aria-hidden className="size-3.5" />Restore<span className="sr-only"> {name}</span>
        </Button>
      )}
      {canDelete && confirm === undefined && (
        <button type="button" className={renderActions ? 'hosting-control' : SETTINGS_LINK} onClick={() => { change.reset(); setConfirm('') }}>
          {renderActions ? 'Delete database' : <>Delete<span className="sr-only"> {name}</span></>}
        </button>
      )}
    </>
  )
  return (
    <div ref={row} id={selected === undefined ? undefined : `database-${id}`} aria-current={selected ? 'location' : undefined}
      className="border-t border-[var(--es-edge)] aria-[current=location]:bg-[var(--es-press)]">
      {renderActions ? renderActions(canRestore || canDelete ? actions : null) : (
        <SettingsRow
          label={<span className="flex flex-wrap items-center gap-x-3 gap-y-1"><strong className="font-medium">{name}</strong><DatabaseStatus status={status} /></span>}
          detail={(
            <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <Engine kind={kind} />
              <span>{catalog.storage_gib} GiB</span>
              <code>{databaseVariable(kind)}</code>
            </span>
          )}
        >
          {actions}
        </SettingsRow>
      )}
      {linked.length > 0 && (
        <div className={cn('flex flex-wrap items-center gap-x-2 gap-y-1 pb-3 text-xs', META)}>
          <span>Linked to</span>
          {linked.map((sandboxId) => renderLink ? renderLink(sandboxId) : catalog.can_link
            ? <Link key={sandboxId} to="/deployments/sandboxes/$sandboxId/deployments/variables" params={{ sandboxId }} className={SETTINGS_LINK}>{sandboxId}</Link>
            : <span key={sandboxId}>{sandboxId}</span>)}
          {catalog.can_delete && <span className="basis-full">Detach all saved and live links before deleting this database.</span>}
        </div>
      )}
      {status === 'storage_error' && <SettingsNote tone="bad">The original volume could not be verified. Contact your operator to recover it.</SettingsNote>}
      {purge && (
        <p className={cn('pb-3 text-xs', META)}>
          {Date.parse(purge) > Date.now() ? <>Restore before <time dateTime={purge} title={new Date(purge).toLocaleString()}>{friendlyTime(purge)}</time> to keep the data.</> : 'The restore window has ended.'}
        </p>
      )}
      {canDelete && confirm !== undefined && (
        <fieldset className="min-w-0 space-y-3 pb-3" disabled={change.isPending}>
          <p className="text-xs leading-5 text-brand-main-200">
            Deleting <strong>{name}</strong> stops the database. You have seven days to restore it before its volume and data are permanently deleted.
          </p>
          <Field label={`Type ${name} to confirm`}>
            <Input autoFocus autoComplete="off" autoCapitalize="none" spellCheck={false}
              className={cn(FIELD, 'max-w-sm font-mono')} value={confirm} onChange={(event) => setConfirm(event.target.value)} />
          </Field>
          <div className="flex flex-wrap items-center gap-3">
            <Button type="button" variant="outline" disabled={confirm !== name || change.isPending} className={cn(BUTTON, 'text-danger')}
              onClick={() => change.mutate({ action: 'retire', id, confirm_name: confirm }, {
                onSuccess: () => { setConfirm(undefined); onChanged?.() },
              })}>
              Delete database
            </Button>
            <button type="button" className={SETTINGS_LINK} onClick={() => { setConfirm(undefined); change.reset() }}>Cancel</button>
          </div>
        </fieldset>
      )}
      {change.error && <p role="alert" className="pb-3 text-xs text-danger">{change.error.message}</p>}
    </div>
  )
}

/** The catalog belongs to the instance, including when no sandbox remains. */
export function DatabaseServices() {
  return useHostingRedesign() ? <LinkedDatabases /> : <DatabaseList />
}

function LinkedDatabases() {
  const hash = useLocation({ select: (location) => location.hash })
  return <DatabaseList hash={hash} />
}

function DatabaseList({ hash }: { hash?: string }) {
  const query = useDatabases()
  const [creating, setCreating] = useState(false)
  if (query.error) {
    return <ListError title="Couldn’t load databases" error={query.error} onRetry={query.refetch} retrying={query.isFetching} />
  }
  const catalog = query.data
  if (!catalog) return <SkelRows count={3} label="Loading databases" lines={1} meta flush className="es-rule-b" />
  const capacityNote = databaseCapacityNote(catalog)
  return (
    <Frame
      title="Databases"
      sub="Run private Postgres and Redis databases on their own volumes. Connect one database to several apps in this instance from each deployment’s Variables page."
    >
      <div className="mt-6 space-y-5 pb-8">
        <SettingsCard
          id="private-databases"
          title={`Databases · ${catalog.services.length} of ${catalog.limit}`}
          action={!creating && !capacityNote && catalog.can_provision && (
            <Button type="button" variant="outline" className={BUTTON} onClick={() => setCreating(true)}>
              <Plus aria-hidden className="size-3.5" />New database
            </Button>
          )}
        >
          {creating && catalog.can_provision && !capacityNote && <DatabaseCreator catalog={catalog} onClose={() => setCreating(false)} />}
          {!creating && !capacityNote && !catalog.services.length && (
            <SettingsNote>{catalog.can_provision ? 'Create your first database to get started.' : 'An instance admin can create a database here.'}</SettingsNote>
          )}
          {catalog.services.map((database) => (
            <DatabaseItem key={database.id} database={database} catalog={catalog} selected={hash === undefined ? undefined : hash === `database-${database.id}`} />
          ))}
          {capacityNote && <SettingsNote>{capacityNote}</SettingsNote>}
        </SettingsCard>
        <p className={cn('text-xs leading-5', META)}>
          Apps receive a private connection URL at runtime. Unpublishing an app or deleting its sandbox keeps the database and its data.
        </p>
      </div>
    </Frame>
  )
}
