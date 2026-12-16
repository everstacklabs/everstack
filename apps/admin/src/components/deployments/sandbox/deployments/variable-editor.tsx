import { ClipboardPaste, Database, LockKeyhole, Plus, ShieldCheck } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import { replayBlock } from '@/lib/replay-privacy'
import { useHostingInfo } from '@/components/layout/shell/hosting-scope'
import { cn } from '@/lib/utils'
import { SETTINGS_LINK, SettingsCard, SettingsNote } from '../settings-rows'
import { Check, Field, FIELD, META } from './page-parts'
import { DatabaseLogo, DatabaseStatus } from './database-controls'
import { DatabasePicker } from './database-picker'
import type { AppVariablesForm } from './use-app-variables'
import { parseEnv, variableProblem, type VariableRow } from './variable-model'

const { Input, Textarea } = ui
const BUTTON = 'h-7 gap-1.5 px-2 text-xs'
const PRIVATE_INPUT = {
  ...replayBlock,
  autoCapitalize: 'none',
  autoComplete: 'off',
  autoCorrect: 'off',
  spellCheck: false,
  'data-1p-ignore': 'true',
  'data-lpignore': 'true',
} as const

export function ReloadVariables({ form, onReload }: { form: AppVariablesForm; onReload: () => void }) {
  return (
    <Button type="button" variant="outline" onClick={() => { form.reload(); onReload() }}>
      {form.count || form.editor ? 'Discard changes and reload' : 'Reload variables'}
    </Button>
  )
}

function VariableFields({ form, row }: { form: AppVariablesForm; row?: VariableRow }) {
  const previous = row?.variable
  const [name, setName] = useState(previous?.name ?? '')
  const [value, setValue] = useState(previous?.value ?? '')
  const [secret, setSecret] = useState(previous?.secret ?? true)
  const [attempted, setAttempted] = useState(false)
  const input = { name, value, secret }
  const original = form.saved?.variables.find((item) => item.name === name)
  const replacing = !!previous && original?.secret
  const multiline = secret && /[\r\n]/.test(value)
  const problem =
    (name !== previous?.name && form.rows.some((item) => item.variable.name === name) && 'This name is already listed. Edit that row instead.') ||
    variableProblem(input, original) ||
    (secret && !value && 'Enter a value for the secret.') || ''
  const stage = () => {
    setAttempted(true)
    if (!problem) form.stage([input])
  }

  return (
    <div
      className="space-y-3 border-t border-[var(--es-edge)] py-3"
      onKeyDown={(event) => {
        if (event.key === 'Escape') form.setEditor(null)
        if (event.key === 'Enter' && event.target instanceof HTMLInputElement && !event.nativeEvent.isComposing) {
          event.preventDefault()
          stage()
        }
      }}
    >
      <div className="grid min-w-0 gap-3 sm:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
        <Field label="Variable name">
          <Input {...PRIVATE_INPUT} autoFocus={!previous} readOnly={!!previous && row?.state !== 'added'} value={name} onChange={(event) => setName(event.target.value)} placeholder="API_KEY" className={cn(FIELD, 'font-mono')} />
        </Field>
        <Field label={replacing ? 'New value' : 'Value'}>
          {secret ? (
            <Input
              {...PRIVATE_INPUT}
              autoComplete="new-password"
              autoFocus={!!previous}
              type="password"
              value={multiline ? '' : value}
              placeholder={multiline ? 'Multiline secret entered' : replacing ? 'Enter a replacement' : 'Secret value'}
              onChange={(event) => setValue(event.target.value)}
              onPaste={(event) => {
                // A password input would silently strip line breaks from a pasted key.
                const pasted = event.clipboardData.getData('text/plain')
                if (/[\n\r]/.test(pasted)) {
                  event.preventDefault()
                  setValue(pasted)
                }
              }}
              className={cn(FIELD, 'font-mono')}
            />
          ) : (
            <Textarea
              {...PRIVATE_INPUT}
              autoFocus={!!previous}
              rows={1}
              value={value}
              placeholder="Plain value"
              onChange={(event) => setValue(event.target.value)}
              className="max-h-48 min-h-8 resize-y font-mono text-[13px]"
            />
          )}
        </Field>
      </div>
      {multiline && <p className={cn('text-xs', META)}>Line breaks are preserved. Type or paste to replace the whole value.</p>}
      <Check label="Secret" checked={secret} onChange={setSecret}>
        Secret <span className={META}>{secret ? 'Saved secrets can only be replaced or removed.' : 'Plain values are visible in this editor.'}</span>
      </Check>
      {attempted && problem && <p role="alert" className="text-xs text-danger">{problem}</p>}
      <div className="flex flex-wrap items-center gap-3">
        <Button type="button" variant="outline" className={BUTTON} onClick={stage}>Stage variable</Button>
        <button type="button" className={SETTINGS_LINK} onClick={() => form.setEditor(null)}>Cancel edit</button>
      </div>
    </div>
  )
}

function PasteEnv({ form }: { form: AppVariablesForm }) {
  const [error, setError] = useState('')
  return (
    <div className="space-y-2 border-t border-[var(--es-edge)] py-3">
      <Field label="Paste .env contents">
        <Input
          {...PRIVATE_INPUT}
          autoFocus
          type="password"
          value=""
          onChange={() => setError('Paste a block here, or use Add variable to type one.')}
          placeholder="Paste NAME=value lines here"
          onKeyDown={(event) => { if (event.key === 'Escape') form.setEditor(null) }}
          onPaste={(event) => {
            // Read the clipboard event directly. Never render the block, even briefly.
            event.preventDefault()
            const result = parseEnv(event.clipboardData.getData('text/plain'), form.saved)
            if (!result.entries) return setError(result.error)
            if (result.entries.some(({ name }) => form.rows.some((row) =>
              row.state !== 'removed' && row.variable.name === name && row.variable.service_id))) {
              return setError('This block would replace a database link. Detach the link first or remove that line and paste again.')
            }
            form.stage(result.entries)
          }}
          className={cn(FIELD, 'font-mono')}
        />
      </Field>
      <p className={cn('text-xs', META)}>Pasting stages each line as a secret and replaces matching names. Review the changes before deploying.</p>
      {error && <p role="alert" className="text-xs text-danger">{error}</p>}
      <button type="button" className={SETTINGS_LINK} onClick={() => form.setEditor(null)}>Cancel paste</button>
    </div>
  )
}

function VariableActions({ row, form }: { row: VariableRow; form: AppVariablesForm }) {
  const { variable, state } = row
  const { secret, name } = variable
  const removed = state === 'removed'
  return (
    <div className="ml-auto flex items-center gap-3">
      {!removed && !variable.service_id && (
        <button type="button" className={SETTINGS_LINK} disabled={!!form.editor} onClick={() => form.setEditor(row)}>
          {secret && state === 'saved' ? 'Replace' : 'Edit'}<span className="sr-only"> {name}</span>
        </button>
      )}
      {state !== 'saved' && (
        <button type="button" className={SETTINGS_LINK} disabled={!!form.editor} onClick={() => form.undo(name)}>
          Undo<span className="sr-only"> changes to {name}</span>
        </button>
      )}
      {!removed && state !== 'added' && (!variable.service_id || form.canDetach(variable.service_id)) && (
        <button type="button" className={SETTINGS_LINK} disabled={!!form.editor} onClick={() => form.remove(name)}>
          {variable.service_id ? 'Detach' : 'Remove'}<span className="sr-only"> {name}</span>
        </button>
      )}
    </div>
  )
}

function VariableTable({ form, appLabel }: { form: AppVariablesForm; appLabel: ReactNode }) {
  const project = useHostingInfo()?.project
  return (
    <>
      <div className="hd-box hd-scroll" tabIndex={0} role="region" aria-label="Application variables">
        <table className="hd-table">
          <thead><tr><th>Name</th>{!project && <th>App</th>}<th>Value</th><th><span className="sr-only">Actions</span></th></tr></thead>
          <tbody>
            {form.rows.map((row) => {
              const { variable, state } = row
              const db = form.databases.data?.services.find(({ id }) => id === variable.service_id)
              return (
                <tr key={variable.name}>
                  <td><code className={cn('text-xs', state === 'removed' && 'line-through')}>{variable.name}</code></td>
                  {!project && <td>{appLabel}</td>}
                  <td>
                    <div className="flex min-w-32 items-center gap-1.5 text-brand-main-200">
                      {db ? (
                        <>
                          <DatabaseLogo kind={db.kind} className="size-3.5" />From
                          <Link className={SETTINGS_LINK} to="/hosting/databases/$databaseId" state={project && { hostingProject: project }}
                            params={{ databaseId: db.id }}>{db.name}</Link>
                          {db.status !== 'ready' && <DatabaseStatus status={db.status} />}
                        </>
                      ) : variable.service_id ? 'Linked database' : variable.secret ? 'Hidden'
                        : <code className="max-w-72 truncate text-xs">{variable.value || 'Empty string'}</code>}
                      {state !== 'saved' && <span className="hd-meta capitalize">{state}</span>}
                    </div>
                  </td>
                  <td>{!form.request && <div className="flex"><VariableActions row={row} form={form} /></div>}</td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      {project && <p className="service-rule hd-meta mt-2"><ShieldCheck size={13} aria-hidden />
        In Production, a changed value goes live with the next release.</p>}
    </>
  )
}

function VariableItem({ row, form, readOnly }: { row: VariableRow; form: AppVariablesForm; readOnly: boolean }) {
  const { variable, state } = row
  const { name, secret } = variable
  const database = form.databases.data?.services.find(({ id }) => id === variable.service_id)
  const removed = state === 'removed'
  return (
    <li className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2 border-t border-[var(--es-edge)] py-3">
      <div className="flex min-w-0 flex-1 basis-60 flex-wrap items-baseline gap-x-4 gap-y-1">
        <span className={cn('min-w-0 flex-1 basis-32 break-all font-mono text-xs', removed ? 'text-brand-main-400 line-through' : 'text-brand-main-100')}>{name}</span>
        {!removed && (
          variable.service_id ? (
            <span className={cn('inline-flex min-w-0 flex-1 basis-28 flex-wrap items-center gap-1.5 break-all text-xs', META)}>
              <Database aria-hidden className="size-3.5 shrink-0" />{database?.name ?? 'Linked database'}
              {database && database.status !== 'ready' && <DatabaseStatus status={database.status} />}
            </span>
          ) : secret ? (
            <span className={cn('inline-flex flex-1 basis-28 items-center gap-1.5 text-xs', META)}>
              <LockKeyhole aria-hidden className="size-3" />{state === 'saved' ? 'Secret set' : 'Secret'}
            </span>
          ) : (
            <span className="min-w-0 flex-1 basis-28 truncate font-mono text-xs text-brand-main-300">{variable.value || <em className={META}>Empty string</em>}</span>
          )
        )}
      </div>
      {state !== 'saved' && <span className={cn('text-xs', removed ? 'text-danger' : 'text-brand-main-200')}>{state === 'added' ? 'Added' : removed ? 'Removed' : 'Updated'}</span>}
      {!readOnly && <VariableActions row={row} form={form} />}
    </li>
  )
}

function ConnectionReview({ form }: { form: AppVariablesForm }) {
  const { request } = form
  if (!request) return form.alreadyLinked ? <SettingsNote>The selected database is already linked.</SettingsNote> : null
  if (request.state === 'loading' || request.state === 'stage' || request.state === 'linked') {
    return <p role="status" className={cn('pb-3 text-xs', META)}>Checking the selected database…</p>
  }
  return (
    <div className="space-y-2 border-t border-[var(--es-edge)] py-3 text-xs">
      {request.state === 'replace' ? (
        <>
          <p className="text-brand-main-200"><code>{request.input.name}</code> is already set. Replacing it will stage a link to {request.name}.</p>
          <div className="flex flex-wrap items-center gap-3">
            <Button type="button" variant="outline" className={BUTTON} onClick={form.replaceWithDatabase}>
              Replace {request.input.name} with {request.name}
            </Button>
            <button type="button" className={SETTINGS_LINK} onClick={form.dismissRequest}>Keep existing</button>
          </div>
        </>
      ) : (
        <>
          <p role="alert" className="text-danger">{request.message}</p>
          <div className="flex flex-wrap items-center gap-3">
            <button type="button" className={SETTINGS_LINK} onClick={() => void form.databases.refetch()}>Check again</button>
            <button type="button" className={SETTINGS_LINK} onClick={form.dismissRequest}>Dismiss connection</button>
          </div>
        </>
      )}
    </div>
  )
}

export function VariableEditor({ form, readOnly = false, worker = false, title = 'Variables', appLabel, disconnectId }: {
  form: AppVariablesForm; readOnly?: boolean; worker?: boolean; title?: string; appLabel?: ReactNode; disconnectId?: string
}) {
  const { editor, saved, error, rows, count } = form
  const actions = !readOnly && saved && !editor && !form.request && (
    <>
      {form.servicesEnabled && (!appLabel || form.databases.data?.can_link) && (
        <Button type="button" variant="transparent" className={BUTTON} onClick={() => form.setEditor('database')}>
          <Database aria-hidden className="size-3.5" />Link database
        </Button>
      )}
      <Button type="button" variant="transparent" className={BUTTON} onClick={() => form.setEditor('paste')}>
        <ClipboardPaste aria-hidden className="size-3.5" />Paste .env
      </Button>
      <Button type="button" variant="outline" className={BUTTON} onClick={() => form.setEditor('add')}>
        <Plus aria-hidden className="size-3.5" />Add variable
      </Button>
    </>
  )
  const candidate = disconnectId && rows.find(({ variable }) => variable.service_id === disconnectId)
  const content = (
    <>
      {error ? (
        <div role="alert" className="flex flex-wrap items-center justify-between gap-2 py-3 text-[13px] text-danger">
          {error}
          <button type="button" className={SETTINGS_LINK} onClick={form.reload}>Try again</button>
        </div>
      ) : !saved ? (
        <p role="status" className={cn('py-3 text-[13px]', META)}>Loading variables…</p>
      ) : (
        <>
          {(!appLabel || count > 0 || editor) && <div className="space-y-1 py-3 text-xs leading-5">
            <p className="text-brand-main-200">
              {worker
                ? readOnly
                  ? 'Rollback uses the latest saved variables for the worker, even for an older release.'
                  : 'The worker receives these values at runtime. Builds don’t receive them.'
                : readOnly
                  ? 'Rollback uses the latest saved variables on every replica, even for an older release.'
                  : 'Every replica gets these values at runtime. Builds, previews and running ports don’t receive them.'}
            </p>
            <p className={META}>People and processes with sandbox access can read the app’s environment, including secrets.</p>
            <p className={META}>On managed instances, saving variables restricts machine access. Scheduled jobs and webhooks can’t run on these machines.</p>
          </div>}
          <ConnectionReview form={form} />
          {disconnectId && !editor && !form.request && (
            candidate && candidate.state === 'saved' && form.canDetach(disconnectId) ? (
              <div className="mb-3 flex flex-wrap items-center gap-3">
                <span>Disconnect <code>{candidate.variable.name}</code> on the next deployment?</span>
                <button type="button" className="hosting-control" onClick={() => form.remove(candidate.variable.name)}>
                  Stage disconnect
                </button>
              </div>
            ) : !candidate ? <SettingsNote>No matching saved link. A live deployment may still use this database.</SettingsNote>
              : candidate.state === 'saved' && !form.databases.isPending && <SettingsNote>Couldn’t verify access to this link.</SettingsNote>
          )}
          {editor === 'database' ? <DatabasePicker form={form} /> :
            editor === 'paste' ? <PasteEnv form={form} /> : editor && <VariableFields form={form} row={editor === 'add' ? undefined : editor} />}
          {rows.length && appLabel ? <VariableTable form={form} appLabel={appLabel} /> : rows.length ? (
            <ul aria-label="Application variables">
              {rows.map((row) => <VariableItem key={row.variable.name} row={row} form={form} readOnly={readOnly || !!form.request} />)}
            </ul>
          ) : !editor && !form.request && <SettingsNote>No variables yet.</SettingsNote>}
          {count > 0 && (
            <p role="status" className={cn('border-t border-[var(--es-edge)] py-2.5 text-xs', META)}>
              {count} {count === 1 ? 'change' : 'changes'} staged. Variables are saved when the deployment is queued, even if it fails.
            </p>
          )}
          {!editor && !form.request && form.problem && <p role="alert" className="pb-3 text-xs text-danger">{form.problem}</p>}
        </>
      )}
    </>
  )
  return (
    <div {...replayBlock}>
      {appLabel ? (
        <>
          {content}
          {actions && <div className="mt-3 flex flex-wrap items-center gap-2">{actions}</div>}
        </>
      ) : (
        <SettingsCard id="deployment-variables" title={title} action={actions}>{content}</SettingsCard>
      )}
    </div>
  )
}
