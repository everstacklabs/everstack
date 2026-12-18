import { Link, useNavigate } from '@tanstack/react-router'
import { Lock } from 'lucide-react'
import { isSandboxRunning } from '@/components/deployments/sandbox/lifecycle'
import { intervalConsequence, intervalOptions } from '@/components/deployments/sandbox/lifecycle-presets'
import { phaseIsBusy, phaseLabel, sandboxPhase } from '@/components/deployments/sandbox/sandbox-model'
import { SandboxQuestions, useSandboxQuestion } from '@/components/deployments/sandbox/sandbox-row-menu'
import { SettingsSelect } from '@/components/deployments/sandbox/settings-rows'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { useSandboxInstance, useUpdateSandboxAutoIntervals } from '@/hooks/deployments/use-sandbox'
import type { SandboxInstance } from '@/server/sandbox'
import { DetailMessage, DetailTabs, Retry, StateDot } from './detail-parts'
import { useHostingPrices } from './hosting-prices'
import type { ProductionSearch } from './hosting-search'
import { HostingSkeleton } from './hosting-skeleton'
import { machineMark } from './project-model'
import { emptyHosting, mapTarget, usePublishDetail, type ProjectService, type serviceProject } from './project-navigation'
import { ResourceMark } from './resource-cards'
import { LockedTab, ownerOnly, ReadOnlyBar, ServiceFrame } from './service-frame'
import { CurrentSizeEstimate, ServiceSettings, sizeRow, webOnlySource } from './service-settings'
import { ServiceShell } from './service-shell'
import { useHostingAccess } from './use-hosting-access'
import { useRefreshProduction } from './use-projects'

type Props = { project: ReturnType<typeof serviceProject>; id: string; tab: ProductionSearch['tab'] }

export function ProjectSandbox({ project, id, tab }: Props) {
  const { service } = project
  const scope = useHostingAccess(true)
  const [, org] = useHostingKey()
  const result = useSandboxInstance(scope.access.sandboxes ? id : undefined, { fresh: true })
  const machine = result.data?.id === id && (!org || !result.data.tenantId || result.data.tenantId === org)
    ? result.data : undefined
  const mark = machine && machineMark(machine)
  const palette = usePublishDetail({
    ...emptyHosting, active: 'overview', crumbMark: <ResourceMark kind="sandbox" mark={mark} className="size-4" />,
  }, project)
  if (scope.query.isError || scope.query.data?.unavailable) return <DetailMessage title="Couldn’t check your access" retry={scope.query.refetch} />
  if (scope.query.isSuccess && !scope.access.sandboxes) return <DetailMessage title="You don’t have access to this sandbox" />
  if (result.isError) return <DetailMessage title="Couldn’t load the sandbox" retry={result.refetch} />
  if (result.isSuccess && (!machine || mark?.phase === 'deleted')) return <DetailMessage title="Sandbox not found" />
  if (!machine || !mark || (scope.access.deploy && scope.policy.isPending)) return <HostingSkeleton />
  const edit = service.caps.production && scope.editApp(id)
  const settings = tab === 'settings' || !edit
  const params = { project: service.environment.project.slug }
  const status = phaseLabel(sandboxPhase(machine))
  return (
    <ServiceFrame service={service} mark={<ResourceMark kind="sandbox" mark={mark} className="size-7" />}
      status={<StateDot label={status} positive={isSandboxRunning(machine)} negative={mark.phase === 'error'} />}
      address={<span className="hd-address"><Lock size={13} aria-hidden />Private, sandbox{mark.spec && ', ' + mark.spec}</span>}>
      <DetailTabs active={settings ? 'settings' : 'shell'}>
        {edit ? <Link to="/hosting/$project/production" params={params} search={{ sandbox: id }}
          activeOptions={{ exact: true }} data-tab-on={!settings ? '' : undefined}>Shell</Link> :
          <LockedTab name="Shell" reason={ownerOnly} />}
        <Link to="/hosting/$project/production" params={params} search={{ sandbox: id, tab: 'settings' }}
          data-tab-on={settings ? '' : undefined}>Settings</Link>
      </DetailTabs>
      {scope.policy.isError && <Retry onRetry={scope.policy.refetch}>Couldn’t check production access.</Retry>}
      {!edit && <ReadOnlyBar />}
      {settings ? <SandboxSettings service={service} machine={machine} edit={edit} remove={edit && scope.remove} />
        : <ServiceShell machine={machine} />}
      {palette}
    </ServiceFrame>
  )
}

function SandboxSettings({ service, machine, edit, remove }: {
  service: ProjectService; machine: SandboxInstance; edit: boolean; remove: boolean
}) {
  const update = useUpdateSandboxAutoIntervals()
  const book = useHostingPrices()
  const refresh = useRefreshProduction(service.environment.project.slug)
  const { question, ask, close } = useSandboxQuestion()
  const navigate = useNavigate()
  const stop = machine.autoStopInterval
  const busy = phaseIsBusy(sandboxPhase(machine))
  return (
    <>
      <ServiceSettings sections={[
        { title: 'Size', rows: [
          sizeRow(machine, edit, book),
          { label: 'Stop when idle', detail: intervalConsequence('stop', stop), rule: !edit ? ownerOnly : undefined,
            field: <><SettingsSelect label="Stop when idle" disabled={!edit || busy || update.isPending}
              value={stop === undefined ? undefined : String(stop)} placeholder="Default"
              options={intervalOptions('stop', stop).map((option) => ({ label: option.label, value: String(option.minutes) }))}
              onChange={(value) => update.mutate({ sandboxId: machine.id, autoStopInterval: Number(value) })} />
              {update.isError && <p role="alert">Couldn’t save the idle time.</p>}</> },
        ], footer: <CurrentSizeEstimate machine={machine} book={book} /> },
        webOnlySource,
        { title: 'Delete ' + service.item.name, rows: [
          { label: 'Delete sandbox', detail: 'Removes the machine, files and SSH tokens. Recovery points stay until they expire.',
            rule: 'Only owners and admins can delete a Production sandbox.',
            field: <button type="button" disabled={!remove || busy} className="hosting-control"
              onClick={() => ask({ kind: 'delete', instance: machine })}>Delete</button> },
        ] },
      ]} />
      {remove && question && <SandboxQuestions question={question} onClose={close}
        onDeleted={() => {
          refresh()
          void navigate(mapTarget(service))
        }} />}
    </>
  )
}
