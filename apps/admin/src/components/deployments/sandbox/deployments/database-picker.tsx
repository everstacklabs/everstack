import { Link } from '@tanstack/react-router'
import { useState } from 'react'
import { Button } from '@everstack/ui/components'
import { cn } from '@/lib/utils'
import type { AppDatabase } from '@/server/app-services'
import { SETTINGS_LINK, SettingsRow } from '../settings-rows'
import { DatabaseCreator, DatabaseStatus, databaseCapacityNote, databaseVariable, Engine } from './database-controls'
import { META } from './page-parts'
import type { AppVariablesForm } from './use-app-variables'

export function DatabasePicker({ form }: { form: AppVariablesForm }) {
  const [creating, setCreating] = useState(false)
  const { databases, rows } = form
  const catalog = databases.data
  const active = rows.filter(({ state }) => state !== 'removed').map(({ variable }) => variable)
  const stage = ({ id, kind }: AppDatabase) => {
    form.stage([{ name: databaseVariable(kind), secret: true, service_id: id }])
  }
  const capacityNote = catalog?.can_provision && databaseCapacityNote(catalog)
  const canCreate = catalog?.can_provision && !capacityNote

  return (
    <div role="group" aria-label="Link database" className="space-y-2 border-t border-[var(--es-edge)] py-3">
      {databases.error ? (
        <p role="alert" className="text-xs text-danger">
          Couldn’t verify available databases.{' '}
          <button type="button" onClick={() => void databases.refetch()} className={SETTINGS_LINK}>Try again</button>
        </p>
      ) : !catalog ? (
        <p role="status" className={cn('text-xs', META)}>Loading databases…</p>
      ) : !catalog.can_link ? (
        <p role="alert" className="text-xs text-danger">You need permission to link a database to this deployment.</p>
      ) : creating && canCreate ? (
        <DatabaseCreator catalog={catalog} existing={active.map(({ name }) => name)} onClose={() => setCreating(false)} onLink={stage} />
      ) : (
        <>
          <p className={cn('text-xs leading-5', META)}>
            Link one Postgres and one Redis database per app. Each replica gets the private connection URL at runtime.
          </p>
          {catalog.services.filter((db) => !db.purge_after).map((db) => {
            const name = databaseVariable(db.kind)
            const previous = active.find((variable) => variable.name === name)
            const linked = previous?.service_id === db.id
            return (
              <SettingsRow key={db.id} label={db.name}
                detail={<span className="flex flex-wrap items-center gap-2"><Engine kind={db.kind} /><code>{name}</code></span>}>
                {db.status !== 'ready' ? <DatabaseStatus status={db.status} /> :
                  linked ? <span className={cn('text-xs', META)}>Linked</span> : (
                    <Button type="button" variant="outline" className="h-7 px-2 text-xs" autoFocus={db.id === form.linkDatabase} onClick={() => stage(db)}>
                      {previous ? `Replace ${name}` : 'Link'}<span className="sr-only">{previous ? ' with ' : ' '}{db.name}</span>
                    </Button>
                  )}
              </SettingsRow>
            )
          })}
          {!catalog.services.some((db) => !db.purge_after) && <p className={cn('text-xs', META)}>No databases available to link.</p>}
          {capacityNote && <p className={cn('text-xs', META)}>{capacityNote}</p>}
        </>
      )}
      {(!creating || !canCreate || databases.error) && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          {canCreate && !databases.error && (
            <Button type="button" variant="outline" className="h-7 px-2 text-xs" onClick={() => setCreating(true)}>New database</Button>
          )}
          <Link to="/deployments/sandboxes" search={{ view: 'databases' }} target="_blank" rel="noopener noreferrer" className={SETTINGS_LINK}>Manage databases</Link>
          <button type="button" onClick={() => form.setEditor(null)} className={SETTINGS_LINK}>Cancel link</button>
        </div>
      )}
    </div>
  )
}
