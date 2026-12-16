import { useState } from 'react'
import { portProblem, suggestPort } from '@/components/deployments/sandbox/deployments/release-model'
import { installationSettingsUrl, startGitHubInstall } from '@/components/settings/integrations/github-connect'
import { gitHubId } from '@/server/github'
import type { PushApproval, PushSettings } from '@/server/hosting-push'
import type { AppStatus } from '@/server/sandbox-app'
import { ProjectForm, type FormOrigin } from './project-forms'
import type { ProjectService } from './project-navigation'
import { maskCredentials } from './release-summary'
import { useInstallations, useRepositories } from './start-github'
import { githubLink } from './start-options'

type Binding = Pick<PushApproval, 'installation_id' | 'repository_id'> & { full_name: string }

// Older releases store a checkout URL, sometimes with an installation.
// A matching name is a candidate only. Select the IDs returned by GitHub.
function ChooseSource({ settings, select }: {
  settings: PushSettings; select: (source: Binding, branch: string) => void
}) {
  const { list, read, pending, canConnect, tenant } = useInstallations({ decimalIds: true })
  const [name, setName] = useState(settings.full_name.toLowerCase())
  const [search, setSearch] = useState('')
  const candidate = githubLink(search) ?? githubLink('github.com/' + search)
  const owner = name.split('/')[0]
  const accounts = read && list.isSuccess ? list.data : []
  const account = accounts.find((row) => row.accountLogin.toLowerCase() === owner &&
    String(row.installationId) === settings.installation_id) ?? accounts.find((row) => row.accountLogin.toLowerCase() === owner)
  const installation = account ? String(account.installationId) : ''
  const repos = useRepositories(installation, name, 1)
  const repository = installation && repos.isSuccess &&
    repos.data.repositories.find((row) => row.fullName.toLowerCase() === name)
  const id = repository && gitHubId(repository.id)
  if (pending || (installation && repos.isPending)) return <p role="status">Checking connected repositories…</p>
  if (list.isError || (installation && repos.isError)) return (
    <p role="alert">Couldn’t check GitHub. <button type="button" className="underline" onClick={() =>
      void (list.isError ? list : repos).refetch()}>Try again</button></p>
  )
  if (!read) return <p role="status">You need access to the connected GitHub repositories to approve this branch.</p>
  if (!repository || !id) return (
    <div className="grid gap-1">
      <p role="status">Grant access to {name} before turning this on.</p>
      <div className="flex flex-wrap items-center gap-3">
        {account ? <a className="underline" href={installationSettingsUrl(account)} target="_blank" rel="noreferrer">
          Manage GitHub access
        </a> : canConnect && <button type="button" className="hosting-control"
          onClick={() => startGitHubInstall(tenant ?? undefined)}>Connect GitHub</button>}
        <button type="button" className="underline" onClick={() => void (account ? repos : list).refetch()}>Check again</button>
      </div>
      <label className="mt-2" htmlFor="push-source">Repository moved or renamed?</label>
      <div className="flex items-center gap-2">
        <input id="push-source" className="project-field" placeholder="owner/repository" autoComplete="off" value={search}
          onChange={(event) => setSearch(event.target.value)} />
        <button type="button" className="hosting-control" disabled={!candidate}
          onClick={() => candidate && setName(candidate.toLowerCase())}>Find</button>
      </div>
    </div>
  )
  return (
    <button type="button" className="hosting-control" onClick={() =>
      select({ installation_id: installation, repository_id: id, full_name: repository.fullName }, repository.defaultBranch)}>
      Select {repository.fullName}
    </button>
  )
}

function validBranch(branch: string) {
  return !!branch && new TextEncoder().encode(branch).length <= 255 && branch !== '@' &&
    !branch.startsWith('-') && !branch.endsWith('.') && !branch.includes('..') && !branch.includes('@{') &&
    !/[ ~^:?*\[\\]/.test(branch) && [...branch].every((c) => c.charCodeAt(0) >= 32 && c.charCodeAt(0) !== 127) &&
    branch.split('/').every((part) => part && !part.startsWith('.') && !part.endsWith('.lock'))
}

export function ApprovePush({ settings, service, app, busy, onApprove, ...origin }: FormOrigin & {
  settings: PushSettings; service: ProjectService; app: AppStatus; busy: boolean; onApprove: (approval: PushApproval) => void
}) {
  const [source, setSource] = useState<Binding | undefined>(() => settings.installation_id && settings.repository_id
    ? { installation_id: settings.installation_id, repository_id: settings.repository_id, full_name: settings.full_name } : undefined)
  const [branch, setBranch] = useState(settings.branch)
  const [port, setPort] = useState(() => String(settings.other_port || suggestPort(settings.port, [])))
  const [confirmed, setConfirmed] = useState(false)
  const services = settings.service_ids?.map((id) => service.model.map.databases.find((db) => db.id === id)?.name || id)
  const problem = !validBranch(branch) ? 'Enter the exact GitHub branch name.'
    : portProblem(String(settings.port), false, app) ||
      (!/^\d+$/.test(port) ? 'Choose a second port.' : portProblem(port, true, app)) ||
      (Number(port) === settings.port ? 'Choose two different ports.' : '')
  const submit = () => {
    if (!confirmed || !source || problem) return
    onApprove({ installation_id: source.installation_id, repository_id: source.repository_id,
      branch, other_port: Number(port), confirm_production: true })
  }
  return (
    <ProjectForm {...origin} title="Deploy on push to Production?" busy={busy} onSubmit={submit}
      description="Future pushes to this branch run in Production with this app’s variables and databases. GitHub write access to the branch means Production access. This includes force pushes and branch recreation."
      disabled={!source || !!problem || !confirmed} submit="Turn on deploys">
      <dl className="push-review">
        <dt>Instance</dt><dd>{settings.instance_id}</dd>
        <dt>Placement</dt><dd>{settings.project_name} / Production
          <code className="block text-brand-main-300">{settings.placement_id}</code>
        </dd>
        <dt>App</dt><dd>{settings.app_name} · Release {settings.active_release_id}</dd>
        <dt>Repository</dt><dd>{source?.full_name ?? settings.full_name}</dd>
        {source && <><dt>GitHub IDs</dt><dd>Installation {source.installation_id} · Repository {source.repository_id}</dd></>}
        <dt>Build</dt><dd><code>{maskCredentials(settings.build) || 'None'}</code></dd>
        <dt>Start</dt><dd><code>{maskCredentials(settings.start)}</code></dd>
        <dt>Variables</dt><dd>{settings.variable_names?.join(', ') || 'None'}</dd>
        <dt>Linked services</dt><dd>{services?.join(', ') || 'None'}</dd>
      </dl>
      {!source && <ChooseSource settings={settings} select={(binding, defaultBranch) => {
        setSource(binding)
        if (!branch) setBranch(defaultBranch || '')
        setConfirmed(false)
      }} />}
      <label className="grid gap-1">Branch
        <input className="project-field font-mono" value={branch} required autoComplete="off"
          onChange={(event) => { setBranch(event.target.value); setConfirmed(false) }} />
      </label>
      <div className="grid grid-cols-2 gap-3">
        <label className="grid gap-1">Live port
          <input className="project-field font-mono" value={settings.port} readOnly />
        </label>
        <label className="grid gap-1">Second port
          <input className="project-field font-mono" inputMode="numeric" required autoComplete="off" value={port}
            onChange={(event) => { setPort(event.target.value); setConfirmed(false) }} />
        </label>
      </div>
      {problem && source ? <p role="alert" className="text-danger">{problem}</p>
        : <p className="text-brand-main-300">Deployments alternate between these ports. The next push starts the first build.</p>}
      <label className="flex items-start gap-2 font-medium">
        <input className="mt-1" type="checkbox" disabled={!source || !!problem} checked={confirmed}
          onChange={(event) => setConfirmed(event.target.checked)} />
        I approve future Production deployments from this branch.
      </label>
    </ProjectForm>
  )
}
