import { useHostingRedesign } from '@/lib/hosting-redesign'
import { Lock, Variable } from 'lucide-react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ListError } from '@/components/layout/shell/list-error'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { cn } from '@/lib/utils'
import type { AppStatus, Release } from '@/server/sandbox-app'
import { detachDatabase } from '@/server/app-services'
import { isSandboxRunning } from '../lifecycle'
import { useDetectedPorts } from '../ports-tab'
import { useActiveInstance } from '../sandbox-context'
import { SETTINGS_LINK, SettingsCard, SettingsNote, SettingsRow } from '../settings-rows'
import { Field, FIELD, FormFooter, Frame, Section } from './page-parts'
import { blockedReason, canRedeploy, isCurrent, isWorkerRelease, portProblem, releaseKind, repeatEndpoint, shortSha, suggestPort } from './release-model'
import { useAppVariables } from './use-app-variables'
import { databaseKey } from './use-databases'
import { useDeployCapabilities, useDeployments, useReleaseSubmit } from './use-deployments'
import { ReloadVariables, VariableEditor } from './variable-editor'

const { Input } = ui

type VariablesProps = {
  sandboxId: string
  databaseId?: string
  onDone: (releaseId: string | undefined) => void
  onCancel: () => void
  onNew?: (databaseId?: string) => void
}

export function DeploymentVariables({ sandboxId, databaseId: requested, onDone, onCancel, onNew }: VariablesProps) {
  const redesign = useHostingRedesign()
  const databaseId = redesign ? requested : undefined
  const capabilities = useDeployCapabilities(sandboxId)
  const { app, releases, error, refetch, isFetching } = useDeployments(sandboxId)
  const permissions = usePermissions()
  const { instance, loading } = useActiveInstance()

  if (capabilities.error && !capabilities.data) {
    return <ListError title="Couldn't load deployment settings" error={capabilities.error} onRetry={capabilities.refetch} retrying={capabilities.isFetching} />
  }
  if (capabilities.data && !capabilities.data.variables) {
    return (
      <ListEmpty icon={Variable} title="Variables are unavailable here" action={<Button variant="outline" onClick={onCancel}>All deployments</Button>}>
        This sandbox needs a gateway that supports runtime variables for managed deployments.
      </ListEmpty>
    )
  }
  if (!permissions.isLoading && !permissions.can('resource:edit')) {
    return (
      <ListEmpty icon={Lock} title="Your role can’t edit variables">
        Ask a workspace admin for permission to edit resources.
      </ListEmpty>
    )
  }
  if (error && !app) return <ListError title="Couldn't load this application" error={error} onRetry={refetch} retrying={isFetching} />
  if (!app || !capabilities.data || loading || permissions.isLoading) {
    return <SkelRows count={3} label="Loading application" lines={1} meta flush className="es-rule-b" />
  }

  const current = releases.find((release) => isCurrent(release, app))
  if (databaseId && !capabilities.data.appServices) {
    return (
      <ListEmpty icon={Lock} title="Database links are unavailable here" action={<Button variant="outline" onClick={onCancel}>All deployments</Button>}>
        This instance needs support for database links to review this connection.
      </ListEmpty>
    )
  }
  if (capabilities.data.appServices && !app.published && !app.active_release && !app.pending_release) {
    return <SavedLinks key={sandboxId} sandboxId={sandboxId} databaseId={databaseId} onNew={onNew} onCancel={onCancel} />
  }
  if (!current || !canRedeploy(current)) {
    return (
      <ListEmpty
        icon={Variable}
        title={app.pending_release ? 'A deployment is in progress' : 'Add variables to a new deployment'}
        action={app.pending_release || !onNew
          ? <Button variant="outline" onClick={onCancel}>All deployments</Button>
          : <Button onClick={() => onNew(databaseId)}>New deployment</Button>}
      >
        {app.pending_release
          ? 'Wait for the first managed release to finish before changing its variables.'
          : databaseId
            ? 'Start a new deployment from GitHub or the workspace to review this database connection.'
            : 'Choose a GitHub repository or the workspace to set variables before the app starts. Publishing a running port leaves its environment unchanged.'}
      </ListEmpty>
    )
  }
  const worker = redesign && isWorkerRelease(current, app)
  if (worker && !capabilities.data.workers) {
    return (
      <ListEmpty icon={Lock} title="Workers are unavailable here" action={<Button variant="outline" onClick={onCancel}>All deployments</Button>}>
        This sandbox needs a gateway that supports private workers.
      </ListEmpty>
    )
  }
  return (
    <VariablesForm
      key={JSON.stringify([sandboxId, databaseId, worker])}
      sandboxId={sandboxId}
      databaseId={databaseId}
      worker={worker}
      app={app}
      current={current}
      servicesEnabled={capabilities.data.appServices}
      running={!!instance && isSandboxRunning(instance)}
      session={instance?.sessionId}
      onDone={onDone}
      onCancel={onCancel}
    />
  )
}

function SavedLinks({ sandboxId, databaseId, onNew, onCancel }: Omit<VariablesProps, 'onDone'>) {
  const form = useAppVariables(sandboxId, true, true)
  const cache = useQueryClient()
  const detach = useMutation({
    mutationFn: ({ name, version }: { name: string; version: string }) => detachDatabase(sandboxId, version, name),
    retry: false,
    onSuccess: () => {
      form.reload()
      void cache.invalidateQueries({ queryKey: databaseKey(), exact: true })
    },
  })
  const links = form.saved?.variables.filter((variable) => variable.service_id)
  return (
    <Frame title="Variables" sub={databaseId
      ? 'This app is unpublished. Start a new deployment to review the selected database connection. Nothing has changed yet.'
      : 'This app is unpublished. Start a new deployment to edit runtime variables or link another database.'}>
      <div className="mt-6 space-y-5">
        <SettingsCard id="saved-links" title="Saved database links">
          {form.error ? <SettingsNote tone="bad">{form.error}</SettingsNote>
            : !links ? <SettingsNote>Loading saved links…</SettingsNote>
              : links.length ? links.map(({ name, service_id }) => (
                <SettingsRow key={name} label={form.databases.data?.services.find(({ id }) => id === service_id)?.name ?? 'Linked database'}
                  detail={<code>{name}</code>}>
                  {service_id && form.canDetach(service_id) && <button type="button" className={SETTINGS_LINK} disabled={detach.isPending}
                    onClick={() => form.saved && detach.mutate({ name, version: form.saved.version })}>
                    Detach<span className="sr-only"> {name}</span>
                  </button>}
                </SettingsRow>
              )) : <SettingsNote>No databases linked.</SettingsNote>}
          {!!links?.length && <SettingsNote>Detaching removes the saved reference immediately. The database and its data stay in your instance.</SettingsNote>}
          {detach.error && <p className="py-3 text-xs text-danger" role="alert">{detach.error.message}</p>}
          {(form.error || detach.error) && <ReloadVariables form={form} onReload={detach.reset} />}
        </SettingsCard>
        <div className="flex flex-wrap items-center gap-3">
          {onNew && <Button type="button" disabled={detach.isPending} onClick={() => onNew(databaseId)}>New deployment</Button>}
          <Button type="button" variant="transparent" onClick={onCancel}>All deployments</Button>
        </div>
      </div>
    </Frame>
  )
}

export function VariablesForm({ sandboxId, databaseId, app, current, worker, running, session, onDone, onCancel, servicesEnabled, appLabel, disconnectId }: Omit<VariablesProps, 'onNew'> & {
  app: AppStatus
  appLabel?: React.ReactNode
  disconnectId?: string
  current: Release
  worker: boolean
  servicesEnabled: boolean
  running: boolean
  session?: string
}) {
  const redesign = useHostingRedesign()
  const variables = useAppVariables(sandboxId, true, servicesEnabled, databaseId)
  const deploy = useReleaseSubmit(sandboxId, onDone, variables.verifyLinks)
  const reviewing = !appLabel || variables.count > 0 || deploy.conflict
  const { data: listeners = [] } = useDetectedPorts(!worker && running ? session : undefined)
  const [baseId, setBaseId] = useState(current.id)
  const [chosenPort, setChosenPort] = useState<string>()
  const activePort = app.port ?? current.port
  const port = worker ? '' : chosenPort ?? suggestPort(activePort, listeners)
  const changed = baseId !== current.id
  const problem = blockedReason(app, running, redesign) ||
    (changed && 'The active deployment changed. Reload before deploying.') ||
    (deploy.conflict && 'Review the latest variables.') ||
    variables.problem ||
    (!variables.count && 'Stage a change to deploy.') ||
    (!worker && portProblem(port, true, { ...app, port: activePort })) ||
    (!worker && listeners.some((item) => item.port === Number(port)) && 'That port is already in use. Choose another.')
  const source = releaseKind(current) === 'github' ? `the pinned commit ${shortSha(current)}`.trimEnd() : 'the current files in /workspace'

  return (
    <form
      noValidate
      className="flex min-h-0 flex-1 flex-col"
      onSubmit={(event) => {
        event.preventDefault()
        if (problem || !variables.patch) return
        void deploy.submit({ ...repeatEndpoint(worker, port), redeploy: baseId, variables: variables.patch })
      }}
    >
      <Frame
        title="Variables"
        inline={!!appLabel}
        sub={!reviewing ? null : worker
          ? `Deploying these variables rebuilds the private worker from ${source} with the same commands. The old and new processes can run briefly at the same time.`
          : `You’re editing the latest saved variables. Deploying rebuilds ${source} with the same commands and replicas. The running app keeps its environment until the new release is ready.`}
      >
        <fieldset disabled={deploy.isPending} className={cn('min-w-0 space-y-7', !appLabel && 'mt-6')}>
          <VariableEditor form={variables} title="Runtime variables" worker={worker} appLabel={appLabel} disconnectId={disconnectId} />
          {!worker && reviewing && (
            <Section title="Deployment">
              <Field label="Unused port" className="max-w-sm" hint="The new release starts beside the current one. Its public address stays the same.">
                <Input type="number" inputMode="numeric" min={1024} max={65535} value={port} onChange={(event) => setChosenPort(event.target.value)} className={cn(FIELD, 'max-w-44 font-mono tabular-nums')} />
              </Field>
            </Section>
          )}
        </fieldset>
        {reviewing && <FormFooter
          label="Deploy changes"
          busyLabel="Deploying"
          busy={deploy.isPending}
          disabled={!!problem}
          error={deploy.error}
          onCancel={onCancel}
          note={problem || (worker ? 'Deploys a private worker. Running compute is billed.' : 'Creates a new public deployment. Running compute is billed.')}
        >
          {(changed || deploy.conflict) && !deploy.isPending && (
            <ReloadVariables form={variables} onReload={() => {
              setBaseId(current.id)
              setChosenPort(undefined)
              deploy.reset()
            }} />
          )}
        </FormFooter>}
      </Frame>
    </form>
  )
}
