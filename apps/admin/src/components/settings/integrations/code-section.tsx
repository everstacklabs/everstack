// What Everstack can do with your code: clone into sandboxes and agents,
// and file issues from Observability, per GitHub account. GitHub is not plan
// gated on the gateway (the RPCs check the caller's role only), so it works
// on every plan.
import { useMemo, useState } from 'react'
import { useQueries } from '@tanstack/react-query'
import { Button, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { ui } from '@everstack/ui'
import { SkelLine } from '@everstack/ui/rows'
import { useSession } from '@/hooks/auth'
import { useAgents } from '@/hooks/deployments/use-agents'
import { useGitHubInstallations, useRemoveGitHubInstallation } from '@/hooks/integrations/use-github'
import { useGitHubIssueAccess, useRecheckGitHubIssueAccess } from '@/hooks/observability/use-issue-github'
import { listGitHubRepositories, type GitHubInstallation } from '@/server/github'
import { GitHubIssueAccess } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { safeGitHubURL } from '@/components/observability/issues/github'
import { cleanErrorMessage } from '@/lib/feature-gate-error'
import { redactUrls } from './destination-test'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { cn } from '@/lib/utils'
import { Chip, ChipSkeletons, Finding, MetaSkeleton, Row, Section, plural, shortDate } from './parts'
import { installationSettingsUrl, startGitHubInstall, type GitHubReturn } from './github-connect'

const { Popover, PopoverTrigger, PopoverContent } = ui

function openOutside(url: string) {
  window.open(url, '_blank', 'noopener,noreferrer')
}

function ConnectButton() {
  const { data: session } = useSession()
  const orgId = session?.user?.organizations?.[0]?.id
  return (
    <Button variant="outline" size="sm" className="h-7" onClick={() => startGitHubInstall(orgId)}>
      <Iconify.Icon icon="lucide:plus" aria-hidden className="size-3.5" />
      Connect GitHub account
    </Button>
  )
}

const PLANNED = (
  <p className="flex items-center gap-2.5 px-4 py-4 text-[13px] text-brand-main-400 md:px-6">
    <Iconify.Icon icon="lucide:clock" aria-hidden className="size-4 shrink-0" />
    Planned, not available yet: GitLab and Bitbucket for code, Jira and Linear for work tracking.
  </p>
)

export function CodeSection({ returning, onRetryReturn }: { returning?: GitHubReturn; onRetryReturn: () => void }) {
  const installs = useGitHubInstallations()
  const { data: session } = useSession()
  const orgId = session?.user?.organizations?.[0]?.id ?? ''
  const sessionReady = !!session?.authenticated
  const accounts = useMemo(() => installs.data ?? [], [installs.data])

  // Same cache entries as useGitHubRepositories(id): one read per account.
  const repoTotals = useQueries({
    queries: accounts.map((a) => ({
      queryKey: ['github-repos', orgId, a.installationId, null, null, null],
      queryFn: () => listGitHubRepositories(orgId, a.installationId),
      enabled: sessionReady && !!orgId && a.installationId > 0,
      staleTime: 60_000,
      refetchOnWindowFocus: false,
      retry: false,
    })),
  })
  const totalsKnown = repoTotals.length > 0 && repoTotals.every((q) => q.isSuccess)
  const totalRepos = repoTotals.reduce((sum, q) => sum + (q.data?.total ?? 0), 0)
  const totalFor = (id: number) => repoTotals[accounts.findIndex((a) => a.installationId === id)]?.data?.total

  const banner = returning && <ReturnBanner state={returning} accounts={accounts} totalFor={totalFor} onRetry={onRetryReturn} />

  if (installs.isLoading) {
    return (
      <>
        <Section id="code" label="Code" headline={<SkelLine className="mt-1.5 h-2.5 w-96 max-w-full" />} actions={<ConnectButton />}>
          {banner}
          <div aria-busy="true" aria-label="Loading GitHub accounts">
            <Row lead={<CloneLead />} meta={<MetaSkeleton />}><ChipSkeletons widths={['w-36', 'w-32']} /></Row>
            <Row lead={<IssuesLead />} meta={<MetaSkeleton />}><ChipSkeletons widths={['w-24', 'w-24']} /></Row>
          </div>
        </Section>
        {PLANNED}
      </>
    )
  }

  if (installs.isError) {
    return (
      <>
        <Section id="code" label="Code" headline={<span className="font-normal text-brand-main-200">Couldn’t load your GitHub accounts.</span>} actions={<ConnectButton />}>
          {banner}
          <div role="alert" className="flex flex-wrap items-center gap-3 border-t border-[var(--es-edge)] px-4 py-3 md:px-6">
            <Iconify.Icon icon="lucide:circle-alert" aria-hidden className="size-4 shrink-0 text-danger" />
            <p className="min-w-0 flex-1 text-[13px] text-brand-main-300">{redactUrls(cleanErrorMessage(installs.error))}</p>
            <Button size="sm" className="h-7" variant="outline" disabled={installs.isFetching} onClick={() => void installs.refetch()}>
              {installs.isFetching ? 'Trying again…' : 'Try again'}
            </Button>
          </div>
        </Section>
        {PLANNED}
      </>
    )
  }

  if (accounts.length === 0) {
    return (
      <>
        <Section id="code" label="Code" headline="Sandboxes and agents can’t pick from your repositories yet." actions={<ConnectButton />}>
          {banner}
          <p className="max-w-2xl px-4 pb-5 text-[13px] text-brand-main-300 md:px-6">
            Install the Everstack GitHub App on an account and choose which repositories it can see. They appear when you create a sandbox or an agent, and errors can be filed as GitHub issues.
          </p>
        </Section>
        {PLANNED}
      </>
    )
  }

  const headline = totalsKnown
    ? `Sandboxes and agents can clone ${plural(totalRepos, 'repository', 'repositories')} from ${plural(accounts.length, 'GitHub account')}.`
    : `Sandboxes and agents can clone from ${plural(accounts.length, 'GitHub account')}.`

  return (
    <>
      <Section id="code" label="Code" headline={headline} actions={<ConnectButton />}>
        {banner}
        <CloneRow accounts={accounts} totalFor={totalFor} />
        <IssuesRow accounts={accounts} />
      </Section>
      {PLANNED}
    </>
  )
}

function CloneLead() {
  return (
    <span className="inline-flex items-center gap-2">
      <Iconify.Icon icon="lucide:git-branch" aria-hidden className="size-4 text-brand-main-300" />
      Clone into sandboxes and agents
    </span>
  )
}

function IssuesLead() {
  return (
    <span className="inline-flex items-center gap-2">
      <Iconify.Icon icon="lucide:bug" aria-hidden className="size-4 text-brand-main-300" />
      File issues from Observability
    </span>
  )
}

function repoMeta(account: GitHubInstallation, total: number | undefined) {
  if (account.repositorySelection === 'all') return total === undefined ? 'all' : `all ${total}`
  return total === undefined ? 'selected' : `${total} selected`
}

/** The account login in a GitHub repository URL, lower-cased. */
export function repoOwner(url: string | undefined): string | undefined {
  if (!url) return undefined
  const m = /github\.com[/:]([^/]+)\//i.exec(url)
  return m?.[1]?.toLowerCase()
}

function CloneRow({ accounts, totalFor }: { accounts: GitHubInstallation[]; totalFor: (id: number) => number | undefined }) {
  const agents = useAgents()
  const logins = new Set(accounts.map((a) => a.accountLogin.toLowerCase()))
  const using = (agents.data ?? []).filter((a) => {
    const owner = repoOwner(a.sandboxConfig?.gitRepoUrl)
    return !!owner && logins.has(owner)
  }).length
  return (
    <Row
      lead={<CloneLead />}
      meta={agents.isLoading ? <MetaSkeleton /> : agents.isError ? null : using > 0 ? `${plural(using, 'agent')} ${using === 1 ? 'uses' : 'use'} them` : 'No agent clones from them yet'}
    >
      {accounts.map((a) => (
        <AccountChip key={a.installationId} account={a} meta={repoMeta(a, totalFor(a.installationId))} />
      ))}
    </Row>
  )
}

function AccountChip({ account, meta }: { account: GitHubInstallation; meta: string }) {
  const remove = useRemoveGitHubInstallation()
  const [confirm, setConfirm] = useState(false)
  const installed = shortDate(account.createdAt)
  const inactive = account.status && account.status !== 'active'
  return (
    <Popover onOpenChange={(open) => !open && setConfirm(false)}>
      <PopoverTrigger asChild>
        <Chip icon="mdi:github" meta={inactive ? account.status : meta}>{account.accountLogin}</Chip>
      </PopoverTrigger>
      <PopoverContent align="start" sideOffset={6} className="w-[min(340px,calc(100vw-2rem))] rounded-lg border-0 bg-[var(--es-raised-bg)] p-3 text-[13px] text-brand-main-50 shadow-[var(--es-shadow-floating)]">
        <p className="flex items-center gap-2 font-medium">
          <Iconify.Icon icon={account.accountType === 'Organization' ? 'lucide:building-2' : 'lucide:user'} aria-hidden className="size-4 text-brand-main-300" />
          <span data-ph-mask="">{account.accountLogin}</span>
          <span className="text-xs font-normal text-brand-main-400">{account.accountType === 'Organization' ? 'Organization' : 'Personal account'}</span>
        </p>
        <p data-ph-mask="" className="mt-1 text-xs text-brand-main-400">
          {account.installedBy ? `Installed by ${account.installedBy}` : 'Installed'}
          {installed ? ` on ${installed}` : ''}
          {' · '}
          {account.repositorySelection === 'all' ? 'all repositories' : 'selected repositories'}
        </p>
        {confirm ? (
          <div className="mt-3 space-y-2">
            <p className="text-brand-main-200">Remove this account? Sandboxes and agents stop seeing its repositories. The app stays installed on GitHub until you uninstall it there.</p>
            <div className="flex gap-2">
              <Button
                size="sm" className="h-7"
                variant="destructive"
                disabled={remove.isPending}
                onClick={() =>
                  remove.mutate(
                    { installationId: account.installationId },
                    { onSuccess: () => toast.success('GitHub account removed'), onError: (e) => toast.error(`Could not remove it: ${redactUrls(cleanErrorMessage(e))}`) },
                  )
                }
              >
                {remove.isPending ? 'Removing…' : 'Remove'}
              </Button>
              <Button size="sm" className="h-7" variant="ghost" onClick={() => setConfirm(false)}>Cancel</Button>
            </div>
          </div>
        ) : (
          <div className="mt-3 flex items-center gap-2">
            <Button size="sm" className="h-7" variant="outline" onClick={() => openOutside(installationSettingsUrl(account))}>
              Choose repositories
              <Iconify.Icon icon="lucide:arrow-up-right" aria-hidden className="size-3.5" />
            </Button>
            <button type="button" className={cn(QUIET_BUTTON, 'ml-auto')} onClick={() => setConfirm(true)}>Remove</button>
          </div>
        )}
      </PopoverContent>
    </Popover>
  )
}

function IssuesRow({ accounts }: { accounts: GitHubInstallation[] }) {
  const access = useGitHubIssueAccess()
  const recheck = useRecheckGitHubIssueAccess()
  if (access.isPending) {
    return <Row lead={<IssuesLead />} meta={<MetaSkeleton />}><ChipSkeletons widths={accounts.map(() => 'w-24')} /></Row>
  }
  if (access.isError) {
    const denied = /permission_denied|permission denied/i.test(String((access.error as Error)?.message ?? ''))
    return (
      <Row
        lead={<IssuesLead />}
        findings={
          <Finding
            tone="muted"
            actions={!denied && (
              <button type="button" className={QUIET_BUTTON} disabled={access.isFetching} onClick={() => void access.refetch()}>
                {access.isFetching ? 'Checking…' : 'Check again'}
              </button>
            )}
          >
            {denied ? 'Members, admins and owners can see whether issues can be filed.' : 'Couldn’t check whether issues can be filed.'}
          </Finding>
        }
      />
    )
  }
  const installs = access.data.installations
  const ready = installs.filter((i) => i.access === GitHubIssueAccess.GITHUB_ISSUE_ACCESS_READY)
  const blocked = installs.filter((i) => i.access !== GitHubIssueAccess.GITHUB_ISSUE_ACCESS_READY)
  return (
    <Row
      lead={<IssuesLead />}
      meta={installs.length > 0 ? `Ready on ${ready.length} of ${plural(installs.length, 'account')}` : null}
      findings={
        blocked.length > 0
          ? blocked.map((i) => {
              const fix = safeGitHubURL(i.fixUrl)
              return (
                <Finding
                  key={String(i.installationId)}
                  note={i.access === GitHubIssueAccess.GITHUB_ISSUE_ACCESS_INSTALLATION_NOT_APPROVED ? 'Cloning still works.' : undefined}
                  actions={
                    <>
                      <button type="button" className={QUIET_BUTTON} disabled={recheck.isPending} onClick={() => recheck.mutate()}>
                        {recheck.isPending ? 'Checking…' : 'Check again'}
                      </button>
                      {fix && (
                        <Button size="sm" className="h-7" variant="outline" onClick={() => openOutside(fix)}>
                          {i.access === GitHubIssueAccess.GITHUB_ISSUE_ACCESS_APP_LACKS_PERMISSION ? 'Fix on GitHub' : 'Approve on GitHub'}
                          <Iconify.Icon icon="lucide:arrow-up-right" aria-hidden className="size-3.5" />
                        </Button>
                      )}
                    </>
                  }
                >
                  <strong data-ph-mask="" className="font-medium text-brand-main-50">{i.accountLogin}</strong>
                  {': '}
                  <span data-ph-mask="">{i.message ? redactUrls(i.message) : 'cannot file issues yet.'}</span>
                </Finding>
              )
            })
          : undefined
      }
    >
      {installs.length === 0 ? (
        <span className="text-[13px] text-brand-main-400">No account can file issues yet.</span>
      ) : (
        installs.map((i) => (
          <Chip key={String(i.installationId)} static icon="mdi:github" meta={i.access === GitHubIssueAccess.GITHUB_ISSUE_ACCESS_READY ? undefined : 'not approved'} className={cn(i.access !== GitHubIssueAccess.GITHUB_ISSUE_ACCESS_READY && 'text-brand-main-300')}>
            {i.accountLogin}
          </Chip>
        ))
      )}
    </Row>
  )
}

function ReturnBanner({ state, accounts, totalFor, onRetry }: {
  state: GitHubReturn
  accounts: GitHubInstallation[]
  totalFor: (id: number) => number | undefined
  onRetry: () => void
}) {
  const base = 'flex flex-wrap items-center gap-x-3 gap-y-2 border-t border-[var(--es-edge)] px-4 py-3 text-[13px] md:px-6'
  if (state.kind === 'linking') {
    return (
      <div role="status" className={cn(base, 'text-brand-main-300')}>
        <Iconify.Icon icon="lucide:loader" aria-hidden className="size-4 animate-spin" />
        Linking the GitHub account you just installed…
      </div>
    )
  }
  if (state.kind === 'requested') {
    return (
      <div role="status" className={cn(base, 'text-brand-main-200')}>
        <Iconify.Icon icon="lucide:clock" aria-hidden className="size-4 text-brand-main-400" />
        The install is waiting for an owner of that GitHub account to approve it. It appears here once they do.
      </div>
    )
  }
  if (state.kind === 'failed') {
    return (
      <div role="alert" className={cn(base, 'text-brand-main-200')}>
        <Iconify.Icon icon="lucide:circle-alert" aria-hidden className="size-4 text-danger" />
        <span className="min-w-0 flex-1">Couldn’t link the GitHub installation you just made. <span className="text-brand-main-400">{state.message}</span></span>
        <Button size="sm" className="h-7" variant="outline" onClick={onRetry}>Try again</Button>
      </div>
    )
  }
  const account = accounts.find((a) => a.installationId === state.installationId) ?? state.installation
  if (!account) return null
  const total = totalFor(account.installationId)
  const what = account.repositorySelection === 'all'
    ? total === undefined ? 'All of its repositories are now available.' : `All ${total} of its repositories are now available.`
    : total === undefined ? 'The repositories you chose are now available.' : `The ${plural(total, 'repository', 'repositories')} you chose ${total === 1 ? 'is' : 'are'} now available.`
  return (
    <div role="status" className={cn(base, 'bg-[var(--es-control-bg)] text-brand-main-200')}>
      <Iconify.Icon icon="lucide:check" aria-hidden className="size-4 text-success" />
      <span className="min-w-0 flex-1">
        <strong data-ph-mask="" className="font-medium text-brand-main-50">{account.accountLogin}</strong> is connected. {what} Linked just now, on your return from GitHub.
      </span>
      <Button size="sm" className="h-7" variant="outline" onClick={() => openOutside(installationSettingsUrl(account))}>
        Choose repositories
        <Iconify.Icon icon="lucide:arrow-up-right" aria-hidden className="size-3.5" />
      </Button>
    </div>
  )
}
