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
import { blockedReason, canRedeploy, isCurrent, portProblem, releaseKind, shortSha, suggestPort } from './release-model'
import { useAppVariables } from './use-app-variables'
import { databaseKey } from './use-databases'
import { useDeployCapabilities, useDeployments, useReleaseSubmit } from './use-deployments'
import { ReloadVariables, VariableEditor } from './variable-editor'

const { Input } = ui

type VariablesProps = {
  linkDatabase?: string
  sandboxId: string
  onDone: (releaseId: string | undefined) => void
  onCancel: () => void
  onNew: () => void
}

export function DeploymentVariables({ sandboxId, linkDatabase, onDone, onCancel, onNew }: VariablesProps) {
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
  if (capabilities.data.appServices && !app.published && !app.active_release && !app.pending_release) {
    return <SavedLinks key={sandboxId} sandboxId={sandboxId} onNew={onNew} onCancel={onCancel} />
  }
  if (!current || !canRedeploy(current)) {
    return (
      <ListEmpty
        icon={Variable}
        title={app.pending_release ? 'A deployment is in progress' : 'Add variables to a new deployment'}
        action={app.pending_release
          ? <Button variant="outline" onClick={onCancel}>All deployments</Button>
          : <Button onClick={onNew}>New deployment</Button>}
      >
        {app.pending_release
          ? 'Wait for the first managed release to finish before changing its variables.'
          : 'Choose a GitHub repository or the workspace to set variables before the app starts. Publishing a running port leaves its environment unchanged.'}
      </ListEmpty>
    )
  }
  return (
    <VariablesForm
      key={sandboxId}
      sandboxId={sandboxId}
      app={app}
      current={current}
      servicesEnabled={capabilities.data.appServices}
      linkDatabase={linkDatabase}
      running={!!instance && isSandboxRunning(instance)}
      session={instance?.sessionId}
      onDone={onDone}
      onCancel={onCancel}
    />
  )
}

function SavedLinks({ sandboxId, onNew, onCancel }: Omit<VariablesProps, 'onDone'>) {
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
    <Frame title="Variables" sub="This app is unpublished. Start a new deployment to edit runtime variables or link another database.">
      <div className="mt-6 space-y-5">
        <SettingsCard id="saved-links" title="Saved database links">
          {form.error ? <SettingsNote tone="bad">{form.error}</SettingsNote>
            : !links ? <SettingsNote>Loading saved links…</SettingsNote>
              : links.length ? links.map(({ name, service_id }) => (
                <SettingsRow key={name} label={form.databases.data?.services.find(({ id }) => id === service_id)?.name ?? 'Linked database'}
                  detail={<code>{name}</code>}>
                  <button type="button" className={SETTINGS_LINK} disabled={detach.isPending}
                    onClick={() => form.saved && detach.mutate({ name, version: form.saved.version })}>
                    Detach<span className="sr-only"> {name}</span>
                  </button>
                </SettingsRow>
              )) : <SettingsNote>No databases linked.</SettingsNote>}
          {!!links?.length && <SettingsNote>Detaching removes the saved reference immediately. The database and its data stay in your instance.</SettingsNote>}
          {detach.error && <p className="py-3 text-xs text-danger" role="alert">{detach.error.message}</p>}
          {(form.error || detach.error) && <ReloadVariables form={form} onReload={detach.reset} />}
        </SettingsCard>
        <div className="flex flex-wrap items-center gap-3">
          <Button type="button" disabled={detach.isPending} onClick={onNew}>New deployment</Button>
          <Button type="button" variant="transparent" onClick={onCancel}>All deployments</Button>
        </div>
      </div>
    </Frame>
  )
}

function VariablesForm({ sandboxId, linkDatabase, app, current, running, session, onDone, onCancel, servicesEnabled }: Omit<VariablesProps, 'onNew'> & {
  app: AppStatus
  current: Release
  servicesEnabled: boolean
  running: boolean
  session?: string
}) {
  const variables = useAppVariables(sandboxId, true, servicesEnabled, linkDatabase)
  const deploy = useReleaseSubmit(sandboxId, onDone)
  const { data: listeners = [] } = useDetectedPorts(running ? session : undefined)
  const [baseId, setBaseId] = useState(current.id)
  const [chosenPort, setChosenPort] = useState<string>()
  const activePort = app.port ?? current.port
  const port = chosenPort ?? suggestPort(activePort, listeners)
  const changed = baseId !== current.id
  const problem = blockedReason(app, running) ||
    (changed && 'The active deployment changed. Reload before deploying.') ||
    (deploy.conflict && 'Review the latest variables.') ||
    variables.problem ||
    (!variables.count && 'Stage a change to deploy.') ||
    portProblem(port, true, { ...app, port: activePort }) ||
    (listeners.some((item) => item.port === Number(port)) && 'That port is already in use. Choose another.')
  const source = releaseKind(current) === 'github' ? `the pinned commit ${shortSha(current)}`.trimEnd() : 'the current files in /workspace'

  return (
    <form
      noValidate
      className="flex min-h-0 flex-1 flex-col"
      onSubmit={(event) => {
        event.preventDefault()
        if (problem || !variables.patch) return
        void deploy.submit({ public: true, redeploy: baseId, port: Number(port), variables: variables.patch })
      }}
    >
      <Frame
        title="Variables"
        sub={`You’re editing the latest saved variables. Deploying rebuilds ${source} with the same commands and replicas. The running app keeps its environment until the new release is ready.`}
      >
        <fieldset disabled={deploy.isPending} className="mt-6 min-w-0 space-y-7">
          <VariableEditor form={variables} title="Runtime variables" />
          <Section title="Deployment">
            <Field label="Unused port" className="max-w-sm" hint="The new release starts beside the current one. Its public address stays the same.">
              <Input type="number" inputMode="numeric" min={1024} max={65535} value={port} onChange={(event) => setChosenPort(event.target.value)} className={cn(FIELD, 'max-w-44 font-mono tabular-nums')} />
            </Field>
          </Section>
        </fieldset>
        <FormFooter
          label="Deploy changes"
          busyLabel="Deploying"
          busy={deploy.isPending}
          disabled={!!problem}
          error={deploy.error}
          onCancel={onCancel}
          note={problem || 'Creates a new public deployment. Running compute is billed.'}
        >
          {(changed || deploy.conflict) && !deploy.isPending && (
            <ReloadVariables form={variables} onReload={() => {
              setBaseId(current.id)
              setChosenPort(undefined)
              deploy.reset()
            }} />
          )}
        </FormFooter>
      </Frame>
    </form>
  )
}
